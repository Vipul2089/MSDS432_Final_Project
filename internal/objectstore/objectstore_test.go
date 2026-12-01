package objectstore

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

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
