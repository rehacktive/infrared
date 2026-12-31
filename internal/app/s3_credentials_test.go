package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"infrared/internal/protocol"
	"infrared/internal/storage"
)

func TestStorageS3Credentials(t *testing.T) {
	ctx := t.Context()
	t.Setenv("AWS_ACCESS_KEY_ID", "")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_CONFIG_FILE", os.DevNull)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", os.DevNull)
	first := storage.CredentialInput{Mode: "keys", AccessKeyID: "DEMO-FIRST-ID", SecretAccessKey: "first-secret-value", SessionToken: "temporary-session-value"}
	second := storage.CredentialInput{Mode: "keys", AccessKeyID: "DEMO-SECOND-ID", SecretAccessKey: "second-secret-value"}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		switch {
		case strings.Contains(auth, "Credential="+first.AccessKeyID+"/"):
			if r.Header.Get("X-Amz-Security-Token") != first.SessionToken {
				t.Error("missing session token")
			}
		case strings.Contains(auth, "Credential="+second.AccessKeyID+"/"):
			if r.Header.Get("X-Amz-Security-Token") != "" {
				t.Error("old token reused")
			}
		default:
			t.Error("missing stored credentials")
		}
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprint(w, "<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>")
	}))
	defer api.Close()
	dir := storage.Disk(t.TempDir())
	path := filepath.Join(t.TempDir(), "custom #.db")
	token := protocol.RandomToken()
	start := func() (http.Handler, accessPolicy) {
		db, err := openDatabase(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		p := accessPolicy{db: db, maxBytes: 4096, adminHash: protocol.TokenHash(token), lifetime: ctx}
		h, err := routes(dir, p)
		if err != nil {
			t.Fatal(err)
		}
		return h, p
	}
	h, p := start()
	state := storageRequest(t, h, token, storage.State{}, "", "")
	cfg := storage.S3Options{Bucket: "demo", Region: "us-east-1", Endpoint: api.URL, PathStyle: true}
	body := func(in storage.CredentialInput) string {
		data, err := json.Marshal(map[string]any{"target": "s3", "s3": cfg, "credentials": in})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	invalid := first
	invalid.SecretAccessKey = ""
	if w := adminRequest(h, "POST", storageAPI+"/check", token, state.Revision, body(invalid)); w.Code != 400 {
		t.Fatal(w.Code)
	}
	state = storageRequest(t, h, token, state, "check", body(first))
	if !state.SavedKeys || !state.Connected || state.ActiveKeys {
		t.Fatal(state)
	}
	info, err := os.Lstat(path + ".s3.key")
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	state = storageRequest(t, h, token, state, "activate", "")
	if !state.ActiveKeys || !state.SameDestination {
		t.Fatal(state)
	}
	if err := p.db.Close(); err != nil {
		t.Fatal(err)
	}
	h, p = start()
	state = storageRequest(t, h, token, storage.State{}, "", "")
	state = storageRequest(t, h, token, state, "check", body(storage.CredentialInput{Mode: "saved"}))
	if !state.Connected || !state.SameDestination {
		t.Fatal(state)
	}
	cfg.Endpoint = "https://another.example.org"
	if w := adminRequest(h, "POST", storageAPI+"/check", token, state.Revision, body(storage.CredentialInput{Mode: "saved"})); w.Code != 400 {
		t.Fatal(w.Code)
	}
	cfg.Endpoint = api.URL
	state = storageRequest(t, h, token, state, "check", body(second))
	if !state.Connected || state.SameDestination {
		t.Fatal("rotation must require activation", state)
	}
	settings, err := storage.CLISettings(ctx, string(dir), path)
	if err != nil {
		t.Fatal(err)
	}
	for opts, want := range map[storage.S3Options]storage.CredentialInput{settings.Active: first, settings.S3: second} {
		dst, err := opts.Open(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got, err := dst.Client.Options().Credentials.Retrieve(ctx)
		if err != nil || got.SecretAccessKey != want.SecretAccessKey || got.AccessKeyID != want.AccessKeyID || got.SessionToken != want.SessionToken {
			t.Fatal("CLI credentials", err)
		}
	}
	var raw string
	if err := p.db.QueryRow("SELECT settings FROM storage WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	w := adminRequest(h, "GET", storageAPI, token, "", "")
	var boxes struct {
		ActiveBox string `json:"active_box"`
		DraftBox  string `json:"draft_box"`
	}
	if err := json.Unmarshal([]byte(raw), &boxes); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{first.AccessKeyID, first.SecretAccessKey, first.SessionToken, second.AccessKeyID, second.SecretAccessKey, boxes.ActiveBox, boxes.DraftBox} {
		if text == "" || strings.Contains(w.Body.String(), text) {
			t.Fatal("credentials in API")
		}
		if text != boxes.ActiveBox && text != boxes.DraftBox && strings.Contains(raw, text) {
			t.Fatal("plaintext in SQLite")
		}
	}
	state = storageRequest(t, h, token, state, "activate", "")
	if !state.ActiveKeys || !state.SameDestination {
		t.Fatal(state)
	}
	if err := os.Remove(path + ".s3.key"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "unexpected")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "unexpected")
	h, _ = start()
	state = storageRequest(t, h, token, storage.State{}, "", "")
	state = storageRequest(t, h, token, state, "check", body(storage.CredentialInput{Mode: "saved"}))
	if state.Failure != "key" || state.Connected {
		t.Fatal(state)
	}
	state = storageRequest(t, h, token, state, "check", body(second))
	if !state.Connected {
		t.Fatal(state)
	}
}
