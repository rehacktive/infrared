package app

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"infrared/internal/protocol"
	"infrared/internal/secrets"
	"infrared/internal/storage"
)

func TestS3MigrationDryRun(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_SESSION_TOKEN", "")
	src := storage.Disk(t.TempDir())
	publishFile(t, src, "1.0.0", "content")
	publishFile(t, src, "1.1.0", "content")
	if err := os.WriteFile(filepath.Join(src.Path("app", "1.1.0"), "blob"), []byte("altered"), 0600); err != nil {
		t.Fatal(err)
	}
	publishFile(t, src, "1.2.0", "content")
	data, err := os.ReadFile(filepath.Join(src.Path("app", "1.2.0"), "release.json"))
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || strings.Contains(r.URL.Path, "/1.1.0/") {
			t.Errorf("richiesta inattesa %s %s", r.Method, r.URL)
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/.infrared-type"):
			io.WriteString(w, "file")
			return
		case strings.Contains(r.URL.Path, "/1.2.0/"):
			// Matching metadata and size alone do not prove the bytes match.
			w.Header().Set("X-Amz-Meta-Infrared", base64.StdEncoding.EncodeToString(data))
			io.WriteString(w, "altered")
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, "<Error><Code>NoSuchKey</Code></Error>")
	}))
	defer api.Close()
	args := []string{"migrate-s3", "-data", string(src), "-dry-run"}
	if err := Run(t.Context(), args); err == nil {
		t.Fatal("missing bucket")
	}
	opts := storage.S3Options{Bucket: "infrared-test", Endpoint: api.URL, Region: "us-east-1", PathStyle: true}
	dst, err := opts.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var report bytes.Buffer
	err = dst.Migrate(t.Context(), src, true, &report)
	if err == nil || !strings.Contains(report.String(), "app@1.0.0  da copiare") || !strings.Contains(report.String(), "app@1.2.0  errore: verifica contenuto S3") || strings.Count(report.String(), protocol.ErrContentMismatch.Error()) != 2 {
		t.Fatalf("%v: %s", err, report.String())
	}
}

func TestS3Migration(t *testing.T) {
	dst, opts := testS3Bucket(t)
	ctx := t.Context()
	src := storage.Disk(t.TempDir())
	first := publishFile(t, src, "1.0.0", "first")
	publishFile(t, src, "1.10.0", "latest")
	if err := os.Remove(filepath.Join(string(src), "app", ".infrared-type")); err != nil {
		t.Fatal(err)
	} // legacy files
	path := filepath.Join(src.Path(first.Name, first.Version), "release.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(bytes.TrimSuffix(data, []byte("}")), []byte(`,"build":"ci-75"}`)...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = src.Publish(protocol.Release{Name: "docker", Version: "2.1.0", Image: "web:2", ImageID: "sha256:" + strings.Repeat("c", 64)}, func(w io.Writer) error {
		_, err := io.WriteString(w, "archive")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	secret := encryptedSecret(t, testIdentity(t), "protected")
	if _, err := src.PublishFile(protocol.Release{Name: "config", Version: "1.2.0", Secret: true}, bytes.NewReader(secret), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := src.PublishPassword(protocol.Release{Name: "manual", Version: "3.0.0"}, strings.NewReader("protected"), "sample"); err != nil {
		t.Fatal(err)
	}
	grant := storage.Filter{FullCatalog: true}
	original, err := src.List(grant)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"migrate-s3", "-data", string(src), "-s3-endpoint", opts.Endpoint, "-s3-path-style", "-s3-bucket", opts.Bucket, "-s3-prefix", opts.Prefix}
	if err := Run(ctx, append(args, "-dry-run")); err != nil {
		t.Fatal(err)
	}
	if kind, err := dst.ComponentType(ctx, "app"); err != nil || kind != "" {
		t.Fatal("dry-run created marker", kind, err)
	}
	if err := Run(ctx, args); err != nil {
		t.Fatal(err)
	}
	catalog, err := dst.List(ctx, grant)
	if err != nil || !slices.Equal(catalog, original) {
		t.Fatalf("catalog: %v, %v", catalog, err)
	}
	if err := (storage.Repository{Remote: dst}).CheckAutomatic(ctx, "manual"); !errors.Is(err, secrets.ErrManualSecret) {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := dst.Migrate(ctx, src, false, &out); err != nil || !strings.Contains(out.String(), "già presenti 5") {
		t.Fatal(out.String(), err)
	}
	checkFile(t, path, string(data))
	checkFile(t, filepath.Join(src.Path("app", "1.0.0"), "blob"), "first")
	// A different local version at the same key cannot replace the original.
	other := storage.Disk(t.TempDir())
	publishFile(t, other, "1.0.0", "other")
	publishFile(t, other, "2.0.0", "next")
	out.Reset()
	if err := dst.Migrate(ctx, other, false, &out); err == nil || !strings.Contains(out.String(), "conflitto S3") {
		t.Fatal(out.String(), err)
	}
	if got, err := dst.Metadata(ctx, "app", "1.0.0"); err != nil || got != first {
		t.Fatal(got, err)
	}
	if _, err := dst.Metadata(ctx, "app", "2.0.0"); err != nil {
		t.Fatal(err)
	}
}
