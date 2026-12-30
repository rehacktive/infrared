package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func TestS3Settings(t *testing.T) {
	ctx := t.Context()
	if client, err := (s3Options{}).open(ctx); err != nil || client != nil {
		t.Fatalf("default: %v, %v", client, err)
	}
	for _, opts := range []s3Options{
		{prefix: "releases"},
		{bucket: "infrared-test", prefix: "../data"},
		{bucket: "infrared-test", endpoint: "http://example.org"},
		{bucket: "infrared-test", endpoint: "https://creds@example.org"},
	} {
		if _, err := opts.open(ctx); err == nil {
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
			data, err := json.Marshal(release{Name: "app", Version: version, Size: 8, SHA256: strings.Repeat("a", 64)})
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
	backend, err := (s3Options{bucket: "infrared-test", prefix: "prod", endpoint: service.URL, region: "us-east-1", pathStyle: true}).open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	grant := clientGrant{Components: []string{"app"}}
	for range 2 {
		items, err := backend.list(t.Context(), grant)
		if err != nil || len(items) != 2 || items[0].Version != "1.10.0" || items[1].Version != "1.9.0" {
			t.Fatal(items, err)
		}
	}
	if heads.Load() != 2 {
		t.Fatalf("HEAD: %d", heads.Load())
	}
	denied.Store(true)
	if results, err := backend.list(t.Context(), grant); err == nil || results != nil {
		t.Fatalf("partial catalog: %v, %v", results, err)
	}
}

// Set INFRARED_TEST_S3_ENDPOINT to an isolated local S3 service with an
// existing infrared-test bucket. Never use live credentials in this test.
func TestS3Releases(t *testing.T) {
	endpoint := os.Getenv("INFRARED_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("imposta INFRARED_TEST_S3_ENDPOINT per il test S3")
	}
	u, err := url.Parse(endpoint)
	if err != nil || !loopback(u.Hostname()) {
		t.Fatal("il test S3 richiede un endpoint locale")
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_REGION", "us-east-1")
	ctx := t.Context()
	options := s3Options{bucket: "infrared-test", prefix: "test/" + randomToken(), endpoint: endpoint, region: "us-east-1", pathStyle: true}
	backend, err := options.open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup := context.WithoutCancel(ctx)
		key := backend.prefix
		page, err := backend.client.ListObjectsV2(cleanup, &s3.ListObjectsV2Input{Bucket: backend.bucket, Prefix: &key})
		if err != nil {
			t.Error(err)
			return
		}
		for _, o := range page.Contents {
			if _, err := backend.client.DeleteObject(cleanup, &s3.DeleteObjectInput{Bucket: backend.bucket, Key: o.Key}); err != nil {
				t.Error(err)
			}
		}
	}()
	token, admin := randomToken(), randomToken()
	p := testPolicy(t, map[string]clientPermissions{"vps": {TokenHash: tokenHash(token), Read: []string{"app"}, Write: []string{"app"}}})
	p.s3 = backend
	p.adminHash = tokenHash(admin)
	local := store(t.TempDir())
	h, err := local.routes(p)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	t.Setenv("INFRARED_URL", srv.URL)
	t.Setenv("INFRARED_PUSH_TOKEN", token)
	t.Setenv("INFRARED_TOKEN", token)
	file := filepath.Join(t.TempDir(), "example")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	push := []string{"push", "-file", file, "app@1.2.0"}
	if err := run(ctx, push); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, push); err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("duplicate: %v", err)
	}
	flags := []string{"publish", "-s3-bucket", options.bucket, "-s3-prefix", options.prefix, "-s3-endpoint", endpoint, "-s3-path-style", "-file", file}
	if err := run(ctx, append(flags, "app@1.0.0")); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.componentType(ctx, "unset"); err != nil {
		t.Fatal(err)
	}
	path := adminReleases + "/private/2.0.0"
	if w := adminRequest(h, "PUT", path, admin, "", "private"); w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	items, err := backend.list(ctx, clientGrant{Components: []string{"app"}})
	if err != nil || len(items) != 2 || items[0].Version != "1.2.0" {
		t.Fatal(items, err)
	}
	if w := adminRequest(h, "GET", "/v1/files/private/2.0.0", token, "", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	output := filepath.Join(t.TempDir(), "output")
	if err := run(ctx, []string{"install", "-out", output, "app"}); err != nil {
		t.Fatal(err)
	}
	checkFile(t, output, "original")
	if files, err := os.ReadDir(string(local)); err != nil || len(files) != 0 {
		t.Fatal("local release persisted", files, err)
	}
	req := httptest.NewRequest("GET", "/v1/files/app/1.2.0", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Range", "bytes=1-3")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 206 || w.Body.String() != "rig" {
		t.Fatal(w.Code, w.Body)
	}
	w = adminRequest(h, "GET", path, admin, "", "")
	if w.Code != 200 || w.Body.String() != "private" {
		t.Fatal(w.Code, w.Body)
	}
	tag := w.Header().Get("ETag")
	if w = adminRequest(h, "DELETE", path, admin, "wrong", ""); w.Code != 412 {
		t.Fatal(w.Code)
	}
	if w = adminRequest(h, "DELETE", path, admin, tag, ""); w.Code != 204 {
		t.Fatal(w.Code)
	}
	if w = adminRequest(h, "GET", path, admin, "", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	secret := encryptedSecret(t, testIdentity(t), "credential")
	repo := repository{store: local, remote: backend}
	item, err := repo.upload(ctx, release{Name: "config", Version: "1.0.0", Secret: true}, bytes.NewReader(secret), nil)
	if err != nil {
		t.Fatal(err)
	}
	if w := adminRequest(h, "GET", adminReleases+"/config/1.0.0", admin, "", ""); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), secret) {
		t.Fatal(w.Code)
	}
	if err := repo.deleteRelease(ctx, item); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.upload(ctx, release{Name: "config", Version: "2.0.0"}, strings.NewReader("plain"), nil); !errors.Is(err, errSecretType) {
		t.Fatal(err)
	}
	// Use a sparse file to exercise the multipart path with little local disk usage.
	archive := filepath.Join(t.TempDir(), "image.tar")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(partSize + 1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, append(flags[:len(flags)-1], archive, "large@1.0.0")); err != nil {
		t.Fatal(err)
	}
	r, err := backend.metadata(ctx, "large", "1.0.0")
	if err != nil || r.Size != partSize+1 {
		t.Fatal(r, err)
	}
	_, err = backend.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: backend.bucket, Key: aws.String("large/1.0.0/blob")})
	if !s3Code(err, "NotFound") {
		t.Fatalf("prefix not isolated: %v", err)
	}
}
