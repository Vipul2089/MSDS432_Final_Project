// Package objectstore reads and writes files in S3-compatible storage:
// SeaweedFS locally, or Google Cloud Storage through its S3 API.
package objectstore

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/middleware"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"obsfabric/internal/config"
)

type Config struct {
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	PathStyle bool
}

// ConfigFromEnv reads the OBJECT_STORE_* settings (LLD-001 §7.1).
func ConfigFromEnv() (Config, error) {
	cfg := Config{
		Region:    config.String("OBJECT_STORE_REGION", "us-east-1"),
		PathStyle: config.String("OBJECT_STORE_PATH_STYLE", "true") == "true",
	}
	for key, dst := range map[string]*string{
		"OBJECT_STORE_ENDPOINT":          &cfg.Endpoint,
		"OBJECT_STORE_BUCKET":            &cfg.Bucket,
		"OBJECT_STORE_ACCESS_KEY_ID":     &cfg.AccessKey,
		"OBJECT_STORE_SECRET_ACCESS_KEY": &cfg.SecretKey,
	} {
		v, err := config.Required(key)
		if err != nil {
			return cfg, err
		}
		*dst = v
	}
	return cfg, nil
}

type Store struct {
	client *s3.Client
	bucket string
}

func New(cfg Config) *Store {
	client := s3.New(s3.Options{
		Region:       cfg.Region,
		BaseEndpoint: aws.String(cfg.Endpoint),
		UsePathStyle: cfg.PathStyle,
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, ""),
		// Only send checksums when the API requires them; S3-compatible
		// stores do not all support the newer checksum headers.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
		APIOptions:                 []func(*middleware.Stack) error{unsignedAcceptEncoding},
	})
	return &Store{client: client, bucket: cfg.Bucket}
}

// unsignedAcceptEncoding keeps the Accept-Encoding header out of the request
// signature. The SDK sets it to "identity" and signs it, but Google Cloud
// Storage's front end rewrites it before checking the signature, which then
// fails with SignatureDoesNotMatch. The header is removed just before
// signing and put back just after, so it is still sent.
func unsignedAcceptEncoding(stack *middleware.Stack) error {
	if _, ok := stack.Finalize.Get("Signing"); !ok {
		return nil
	}
	var saved string // the stack is built per call, so this is per request
	remove := middleware.FinalizeMiddlewareFunc("RemoveAcceptEncoding", func(
		ctx context.Context, in middleware.FinalizeInput, next middleware.FinalizeHandler,
	) (middleware.FinalizeOutput, middleware.Metadata, error) {
		if req, ok := in.Request.(*smithyhttp.Request); ok {
			saved = req.Header.Get("Accept-Encoding")
			req.Header.Del("Accept-Encoding")
		}
		return next.HandleFinalize(ctx, in)
	})
	restore := middleware.FinalizeMiddlewareFunc("RestoreAcceptEncoding", func(
		ctx context.Context, in middleware.FinalizeInput, next middleware.FinalizeHandler,
	) (middleware.FinalizeOutput, middleware.Metadata, error) {
		if req, ok := in.Request.(*smithyhttp.Request); ok && saved != "" {
			req.Header.Set("Accept-Encoding", saved)
		}
		return next.HandleFinalize(ctx, in)
	})
	if err := stack.Finalize.Insert(remove, "Signing", middleware.Before); err != nil {
		return err
	}
	return stack.Finalize.Insert(restore, "Signing", middleware.After)
}

// URI returns the s3:// address of key.
func (s *Store) URI(key string) string {
	return "s3://" + s.bucket + "/" + key
}

// PutFile uploads the local file at path to key.
func (s *Store) PutFile(ctx context.Context, key, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
		Body:   f,
	})
	return err
}

// Ping fails if the bucket cannot be reached.
func (s *Store) Ping(ctx context.Context) error {
	_, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(s.bucket)})
	return err
}

func (s *Store) Put(ctx context.Context, key string, body []byte) error {
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
		Body:   bytes.NewReader(body),
	})
	return err
}

func (s *Store) Get(ctx context.Context, key string) ([]byte, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		return nil, err
	}
	defer out.Body.Close()
	return io.ReadAll(out.Body)
}

// Size returns the size of the object at key in bytes.
func (s *Store) Size(ctx context.Context, key string) (int64, error) {
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		return 0, err
	}
	return aws.ToInt64(out.ContentLength), nil
}

// DeletePrefix deletes every object whose key starts with prefix. Deleting
// an empty prefix is not an error.
func (s *Store) DeletePrefix(ctx context.Context, prefix string) error {
	if prefix == "" {
		return errors.New("refusing to delete the whole bucket")
	}
	p := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
		Prefix: aws.String(prefix),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, obj := range page.Contents {
			if err := s.Delete(ctx, aws.ToString(obj.Key)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Delete deletes one object. A missing object is not an error: SeaweedFS
// reports success, Google Cloud Storage reports NoSuchKey.
func (s *Store) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr.ErrorCode() == "NoSuchKey" {
		return nil
	}
	return err
}

// Key returns the object key of an s3:// URI in this bucket.
func (s *Store) Key(uri string) (string, error) {
	prefix := "s3://" + s.bucket + "/"
	if !strings.HasPrefix(uri, prefix) {
		return "", errors.New("uri " + uri + " is not in bucket " + s.bucket)
	}
	return strings.TrimPrefix(uri, prefix), nil
}
