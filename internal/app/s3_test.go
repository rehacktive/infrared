package app

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"infrared/internal/protocol"
	"infrared/internal/secrets"
	"infrared/internal/storage"
)

// Set INFRARED_TEST_S3_ENDPOINT to an isolated local S3 service with an
// existing infrared-test bucket. Never use live credentials in this test.
func testS3Bucket(t *testing.T) (*storage.S3Store, storage.S3Options) {
	t.Helper()
	endpoint := os.Getenv("INFRARED_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("imposta INFRARED_TEST_S3_ENDPOINT per il test S3")
	}
	u, err := url.Parse(endpoint)
	if err != nil || !protocol.Loopback(u.Hostname()) {
		t.Fatal("il test S3 richiede un endpoint locale")
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_REGION", "us-east-1")
	ctx := t.Context()
	options := storage.S3Options{Bucket: "infrared-test", Prefix: "test/" + protocol.RandomToken(), Endpoint: endpoint, Region: "us-east-1", PathStyle: true}
	backend, err := options.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup := context.WithoutCancel(ctx)
		key := options.Prefix + "/"
		page, err := backend.Client.ListObjectsV2(cleanup, &s3.ListObjectsV2Input{Bucket: &options.Bucket, Prefix: &key})
		if err != nil {
			t.Error(err)
			return
		}
		for _, o := range page.Contents {
			if _, err := backend.Client.DeleteObject(cleanup, &s3.DeleteObjectInput{Bucket: &options.Bucket, Key: o.Key}); err != nil {
				t.Error(err)
			}
		}
	})
	return backend, options
}

func TestS3Releases(t *testing.T) {
	backend, options := testS3Bucket(t)
	endpoint := options.Endpoint
	ctx := t.Context()
	token, admin := protocol.RandomToken(), protocol.RandomToken()
	p := testPolicy(t, map[string]clientPermissions{"vps": {TokenHash: protocol.TokenHash(token), Read: []string{"app"}, Write: []string{"app"}}})
	p.s3 = backend
	p.adminHash = protocol.TokenHash(admin)
	local := storage.Disk(t.TempDir())
	h, err := routes(local, p)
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
	if err := Run(ctx, push); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, push); err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("duplicate: %v", err)
	}
	flags := []string{"publish", "-s3-bucket", options.Bucket, "-s3-prefix", options.Prefix, "-s3-endpoint", endpoint, "-s3-path-style", "-file", file}
	if err := Run(ctx, append(flags, "app@1.0.0")); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.ComponentType(ctx, "unset"); err != nil {
		t.Fatal(err)
	}
	path := adminReleases + "/private/2.0.0"
	if w := adminRequest(h, "PUT", path, admin, "", "private"); w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	items, err := backend.List(ctx, storage.Filter{Components: []string{"app"}})
	if err != nil || len(items) != 2 || items[0].Version != "1.2.0" {
		t.Fatal(items, err)
	}
	if w := adminRequest(h, "GET", "/v1/files/private/2.0.0", token, "", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	output := filepath.Join(t.TempDir(), "output")
	if err := Run(ctx, []string{"install", "-out", output, "app"}); err != nil {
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
	repo := storage.Repository{Disk: local, Remote: backend}
	item, err := repo.Upload(ctx, protocol.Release{Name: "config", Version: "1.0.0", Secret: true}, bytes.NewReader(secret), nil)
	if err != nil {
		t.Fatal(err)
	}
	if w := adminRequest(h, "GET", adminReleases+"/config/1.0.0", admin, "", ""); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), secret) {
		t.Fatal(w.Code)
	}
	if err := repo.DeleteRelease(ctx, item); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Upload(ctx, protocol.Release{Name: "config", Version: "2.0.0"}, strings.NewReader("plain"), nil); !errors.Is(err, secrets.ErrSecretType) {
		t.Fatal(err)
	}
	// Use a sparse file to exercise the multipart path with little local disk usage.
	archive := filepath.Join(t.TempDir(), "image.tar")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(storage.PartSize + 1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, append(flags[:len(flags)-1], archive, "large@1.0.0")); err != nil {
		t.Fatal(err)
	}
	r, err := backend.Metadata(ctx, "large", "1.0.0")
	if err != nil || r.Size != storage.PartSize+1 {
		t.Fatal(r, err)
	}
	_, err = backend.Client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &options.Bucket, Key: aws.String("large/1.0.0/blob")})
	if !storage.S3Code(err, "NotFound") {
		t.Fatalf("prefix not isolated: %v", err)
	}
}
