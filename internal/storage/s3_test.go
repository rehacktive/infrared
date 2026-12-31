package storage

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"infrared/internal/protocol"
)

func TestS3Settings(t *testing.T) {
	ctx := t.Context()
	if client, err := (S3Options{}).Open(ctx); err != nil || client != nil {
		t.Fatalf("default: %v, %v", client, err)
	}
	for _, opts := range []S3Options{
		{Prefix: "releases"},
		{Bucket: "infrared-test", Prefix: "../data"},
		{Bucket: "infrared-test", Endpoint: "http://example.org"},
		{Bucket: "infrared-test", Endpoint: "https://creds@example.org"},
	} {
		if _, err := opts.Open(ctx); err == nil {
			t.Fatal("configurazione S3 non valida accettata")
		}
	}
}

func TestS3Catalog(t *testing.T) {
	// Run the real SDK against a paginated LIST. Forbidden entries must never
	// trigger a HEAD. A failed page must not return a partial catalog.
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	var heads atomic.Int32
	var denied atomic.Bool
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			t.Error("unsigned request")
		}
		switch {
		case r.Method == "GET" && r.URL.Query().Get("prefix") == "prod/" && r.URL.Query().Get("list-type") == "2":
			w.Header().Set("Content-Type", "application/xml")
			version := "1.9.0"
			next := "<IsTruncated>true</IsTruncated><NextContinuationToken>more</NextContinuationToken>"
			if r.URL.Query().Get("continuation-token") == "more" {
				if denied.Load() {
					http.Error(w, "<Error><Code>AccessDenied</Code></Error>", 403)
					return
				}
				version = "1.10.0"
				next = "<IsTruncated>false</IsTruncated>"
			}
			fmt.Fprintf(w, `<ListBucketResult>%s<Contents><Key>prod/app/%s/blob</Key><Size>8</Size><ETag>"object"</ETag><LastModified>2020-01-01T00:00:00Z</LastModified></Contents>
   <Contents><Key>prod/private/1.0.0/blob</Key></Contents><Contents><Key>prod/app/.infrared-type</Key></Contents></ListBucketResult>`, next, version)
		case r.Method == "HEAD" && strings.HasPrefix(r.URL.Path, "/infrared-test/prod/app/"):
			heads.Add(1)
			version := strings.Split(r.URL.Path, "/")[4]
			data, err := json.Marshal(protocol.Release{Name: "app", Version: version, Size: 8, SHA256: strings.Repeat("a", 64)})
			if err != nil {
				t.Error(err)
			}
			w.Header().Set("Content-Length", "8")
			w.Header().Set("ETag", `"object"`)
			w.Header().Set("X-Amz-Meta-Infrared", base64.StdEncoding.EncodeToString(data))
		default:
			t.Errorf("unexpected S3 request: %s %s", r.Method, r.URL)
			w.WriteHeader(403)
		}
	}))
	defer service.Close()
	backend, err := (S3Options{Bucket: "infrared-test", Prefix: "prod", Endpoint: service.URL, Region: "us-east-1", PathStyle: true}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	grant := Filter{Components: []string{"app"}}
	for range 2 {
		items, err := backend.List(t.Context(), grant)
		if err != nil || len(items) != 2 || items[0].Version != "1.10.0" || items[1].Version != "1.9.0" {
			t.Fatal(items, err)
		}
	}
	if heads.Load() != 2 {
		t.Fatalf("HEAD: %d", heads.Load())
	}
	denied.Store(true)
	if results, err := backend.List(t.Context(), grant); err == nil || results != nil {
		t.Fatalf("partial catalog: %v, %v", results, err)
	}
}
