package objectstore

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Google Cloud Storage rewrites Accept-Encoding before checking the
// signature, so the header must be sent but not signed.
func TestAcceptEncodingSentButNotSigned(t *testing.T) {
	var auth, enc []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		enc = append(enc, r.Header.Get("Accept-Encoding"))
		if len(auth) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable) // the retry must be signed the same way
		}
	}))
	defer srv.Close()

	s := New(Config{Endpoint: srv.URL, Region: "auto", Bucket: "b", AccessKey: "k", SecretKey: "s", PathStyle: true})
	if err := s.Put(context.Background(), "k", []byte("v")); err != nil {
		t.Fatal(err)
	}
	if len(auth) != 2 {
		t.Fatalf("%d requests, want 2", len(auth))
	}
	for i := range auth {
		if !strings.Contains(auth[i], "SignedHeaders=") || strings.Contains(auth[i], "accept-encoding") {
			t.Errorf("request %d: Authorization = %q, want accept-encoding unsigned", i, auth[i])
		}
		if enc[i] != "identity" {
			t.Errorf("request %d: Accept-Encoding = %q, want identity", i, enc[i])
		}
	}
}

// Google Cloud Storage answers a delete of a missing object with 404
// NoSuchKey, where SeaweedFS answers 204.
func TestDeleteMissingObject(t *testing.T) {
	for _, tc := range []struct {
		status  int
		code    string
		wantErr bool
	}{
		{http.StatusNotFound, "NoSuchKey", false},
		{http.StatusForbidden, "AccessDenied", true},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(tc.status)
			fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>m</Message></Error>`, tc.code)
		}))
		s := New(Config{Endpoint: srv.URL, Region: "auto", Bucket: "b", AccessKey: "k", SecretKey: "s", PathStyle: true})
		err := s.Delete(context.Background(), "cold/part-0.parquet")
		srv.Close()
		if (err != nil) != tc.wantErr {
			t.Errorf("%d %s: err = %v, want error %t", tc.status, tc.code, err, tc.wantErr)
		}
	}
}
