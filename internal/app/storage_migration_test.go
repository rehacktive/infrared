package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"infrared/internal/protocol"
	"infrared/internal/storage"
)

// Start with a remote-only catalog. A local file with the same component but
// a different version must not enter the bucket-to-bucket transfer.
func TestS3BucketMigration(t *testing.T) {
	src, active := testS3Bucket(t)
	ctx := t.Context()
	fixtures := storage.Disk(t.TempDir())
	first := publishFile(t, fixtures, "1.0.0", "build")
	publishFile(t, fixtures, "1.8.0", "update")
	path := filepath.Join(fixtures.Path(first.Name, first.Version), "release.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(bytes.TrimSuffix(data, []byte("}")), []byte(`,"build":{"job":"weekly","commit":"a123"}}`)...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := fixtures.Publish(protocol.Release{Name: "image", Version: "2.0.0", Image: "example:2", ImageID: "sha256:" + strings.Repeat("a", 64)}, func(w io.Writer) error {
		_, err := io.WriteString(w, "test-image")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	encrypted := encryptedSecret(t, testIdentity(t), "private")
	if _, err := fixtures.PublishFile(protocol.Release{Name: "config", Version: "3.0.0", Secret: true}, bytes.NewReader(encrypted), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := fixtures.PublishPassword(protocol.Release{Name: "password", Version: "4.0.0"}, strings.NewReader("private"), "sample"); err != nil {
		t.Fatal(err)
	}
	if err := src.Migrate(ctx, fixtures, false, io.Discard); err != nil {
		t.Fatal(err)
	}

	// Create an independent destination in the isolated local emulator.
	other := active
	other.Bucket = "copy-" + protocol.RandomToken()[:16]
	other.Prefix = "releases"
	dst, err := other.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dst.Client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &other.Bucket}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.WithoutCancel(ctx)
		page, err := dst.Client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: &other.Bucket})
		if err != nil {
			t.Error(err)
			return
		}
		for _, o := range page.Contents {
			if _, err := dst.Client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &other.Bucket, Key: o.Key}); err != nil {
				t.Error(err)
			}
		}
		if _, err := dst.Client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: &other.Bucket}); err != nil {
			t.Error(err)
		}
	})
	// The two credential providers and all paths must remain independent.
	db, err := openDatabase(filepath.Join(t.TempDir(), "storage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	token := protocol.RandomToken()
	local := storage.Disk(t.TempDir())
	publishFile(t, local, "7.0.0", "disk-only")
	p := accessPolicy{db: db, maxBytes: 4096, adminHash: protocol.TokenHash(token), lifetime: ctx, s3: src}
	h, err := routes(local, p)
	if err != nil {
		t.Fatal(err)
	}
	state := storageRequest(t, h, token, storage.State{}, "", "")
	if w := adminRequest(h, "POST", storageAPI+"/adopt", token, state.Revision, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	p.s3 = nil
	h, err = routes(local, p)
	if err != nil {
		t.Fatal(err)
	}
	state = storageRequest(t, h, token, storage.State{}, "", "")
	draft, err := json.Marshal(map[string]any{"target": "s3", "s3": other, "credentials": storage.CredentialInput{Mode: "keys", AccessKeyID: "test", SecretAccessKey: "test"}})
	if err != nil {
		t.Fatal(err)
	}
	state = storageRequest(t, h, token, state, "check", string(draft))
	if state.Total != 5 || state.Pending != 5 || state.Active != active || state.Failed+state.Conflicts != 0 {
		t.Fatal(state)
	}
	if w := adminRequest(h, "POST", storageAPI+"/activate", token, state.Revision, ""); w.Code != 409 {
		t.Fatal(w.Code)
	}
	state = storageRequest(t, h, token, state, "migrate", "")
	if state.Verified != 5 || state.Failed+state.Pending+state.Conflicts != 0 || state.Active != active {
		t.Fatal(state)
	}
	if w := adminRequest(h, "GET", adminReleases+"/app/1.0.0", token, "", ""); w.Code != 200 || w.Body.String() != "build" {
		t.Fatal(w.Code)
	}
	// Versions added while the transfer is running are caught at cutover.
	if w := adminRequest(h, "PUT", adminReleases+"/app/2.0.0", token, "", "during"); w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	state = storageRequest(t, h, token, state, "activate", "")
	if state.Active != active || state.Pending != 1 || state.Verified != 5 {
		t.Fatal(state)
	}
	state = storageRequest(t, h, token, state, "migrate", "")
	if state.Verified != 6 {
		t.Fatal(state)
	}
	state = storageRequest(t, h, token, state, "activate", "")
	if state.Active.Bucket != other.Bucket || !state.ActiveKeys {
		t.Fatal(state)
	}
	all := storage.Filter{FullCatalog: true}
	items, err := src.List(ctx, all)
	if err != nil || len(items) != 6 {
		t.Fatal(items, err)
	}
	for _, item := range items {
		got, err := dst.Metadata(ctx, item.Name, item.Version)
		if err != nil || got != item {
			t.Fatal(item, got, err)
		}
		if item.Version == "2.0.0" && item.Name == "app" {
			continue
		}
		dir := fixtures.Path(item.Name, item.Version)
		blob, err := os.ReadFile(filepath.Join(dir, "blob"))
		if err != nil {
			t.Fatal(err)
		}
		w := adminRequest(h, "GET", adminReleases+"/"+item.Name+"/"+item.Version, token, "", "")
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), blob) {
			t.Fatal(item, w.Code)
		}
	}
	// A different local build with the same version cannot be overwritten.
	publishFile(t, local, "1.0.0", "conflict")
	state = storageRequest(t, h, token, state, "check", `{"target":"disk"}`)
	if state.Conflicts != 1 || state.Pending != 5 || state.Failed != 0 {
		t.Fatal(state)
	}
	if w := adminRequest(h, "POST", storageAPI+"/activate", token, state.Revision, ""); w.Code != 409 {
		t.Fatal(w.Code)
	}
	checkFile(t, filepath.Join(local.Path("app", "1.0.0"), "blob"), "conflict")
	if err := os.RemoveAll(local.Path("app", "1.0.0")); err != nil {
		t.Fatal(err)
	}
	state = storageRequest(t, h, token, state, "check", `{"target":"disk"}`)
	if state.Pending != 6 {
		t.Fatal(state)
	}
	state = storageRequest(t, h, token, state, "migrate", "")
	if state.Verified != 6 || state.Failed+state.Conflicts != 0 {
		t.Fatal(state)
	}
	state = storageRequest(t, h, token, state, "activate", "")
	if state.Active.Bucket != "" || state.Phase != "activated" {
		t.Fatal(state)
	}
	for _, item := range items {
		got, err := local.Metadata(item.Name, item.Version)
		if err != nil || got != item {
			t.Fatal(item, got, err)
		}
		checkFile(t, filepath.Join(string(local), item.Name, ".infrared-type"), item.ComponentType())
	}
	checkFile(t, filepath.Join(local.Path(first.Name, first.Version), "release.json"), string(data))
	checkFile(t, filepath.Join(local.Path(first.Name, first.Version), "blob"), "build")
	checkFile(t, filepath.Join(local.Path("config", "3.0.0"), "blob"), string(encrypted))
	checkFile(t, filepath.Join(local.Path("app", "7.0.0"), "blob"), "disk-only")
	if _, err := dst.Client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &other.Bucket, Key: aws.String(other.Prefix + "/" + "app/7.0.0/blob")}); !storage.S3Code(err, "NotFound") {
		t.Fatal(err)
	}
}
