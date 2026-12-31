package app

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"infrared/internal/protocol"
	"infrared/internal/storage"
)

const storageAPI = "/admin/api/storage"

func storageRequest(t *testing.T, h http.Handler, token string, previous storage.State, op, body string) storage.State {
	t.Helper()
	get := func() storage.State {
		w := adminRequest(h, "GET", storageAPI, token, "", "")
		var state storage.State
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &state) != nil || state.Revision == "" {
			t.Fatal(w.Code, w.Body)
		}
		return state
	}
	if op == "" {
		return get()
	}
	w := adminRequest(h, "POST", storageAPI+"/"+op, token, previous.Revision, body)
	if w.Code != 202 {
		t.Fatal(op, w.Code, w.Body)
	}
	until := time.Now().Add(20 * time.Second)
	for {
		state := get()
		if !state.Running {
			return state
		}
		if time.Now().After(until) {
			t.Fatalf("timeout %s: %+v", op, state)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStorageAdmin(t *testing.T) {
	token := protocol.RandomToken()
	p := testPolicy(t, nil)
	p.adminHash = protocol.TokenHash(token)
	data := storage.Disk(t.TempDir())
	h, err := routes(data, p)
	if err != nil {
		t.Fatal(err)
	}
	if w := adminRequest(h, "GET", storageAPI, "", "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	st := storageRequest(t, h, token, storage.State{}, "", "")
	if st.Target != "disk" || st.Active.Bucket != "" || st.Pinned {
		t.Fatal(st)
	}
	for _, body := range []string{
		`{"target":"s3","s3":{"bucket":"my-app","secret":"not-allowed"}}`,
		`{"target":"s3","s3":{"bucket":"my-app","endpoint":"https://name:password@bucket.example/"}}`,
		`{"target":"s3","s3":{"bucket":"my-app","prefix":"../other"}}`,
		`{"target":"s3","s3":{}}`,
	} {
		if w := adminRequest(h, "POST", storageAPI+"/check", token, st.Revision, body); w.Code != 400 {
			t.Error(w.Code, w.Body)
		}
	}
	if w := adminRequest(h, "POST", storageAPI+"/activate", token, st.Revision, ""); w.Code != 409 {
		t.Fatal(w.Code)
	}
	prev := st
	st = storageRequest(t, h, token, st, "check", `{"target":"disk"}`)
	if !st.Connected || st.Revision == prev.Revision {
		t.Fatal(st)
	}
	if w := adminRequest(h, "POST", storageAPI+"/check", token, prev.Revision, `{"target":"disk"}`); w.Code != 412 {
		t.Fatal(w.Code)
	}
	if err := Run(t.Context(), []string{"migrate-s3", "-data", string(data), "-dry-run"}); err == nil {
		t.Fatal("missing destination")
	}
}

func TestAdoptStorageFlags(t *testing.T) {
	token := protocol.RandomToken()
	policy := testPolicy(t, nil)
	policy.adminHash = protocol.TokenHash(token)
	opts := storage.S3Options{Bucket: "infrared-test", Region: "us-east-1", Prefix: "ci"}
	policy.s3 = &storage.S3Store{Options: opts}
	h, err := routes(storage.Disk(t.TempDir()), policy)
	if err != nil {
		t.Fatal(err)
	}
	st := storageRequest(t, h, token, storage.State{}, "", "")
	if !st.Pinned || st.Adopted {
		t.Fatal(st)
	}
	if w := adminRequest(h, "POST", storageAPI+"/check", token, st.Revision, `{"target":"disk"}`); w.Code != 409 {
		t.Fatal(w.Code)
	}
	w := adminRequest(h, "POST", storageAPI+"/adopt", token, st.Revision, "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	saved, _, err := storage.ReadStorage(t.Context(), policy.db)
	if err != nil || saved.Active != opts || saved.S3 != opts {
		t.Fatal(saved, err)
	}
}

func TestS3StorageSwitch(t *testing.T) {
	_, opts := testS3Bucket(t)
	ctx := t.Context()
	token := protocol.RandomToken()
	data := storage.Disk(t.TempDir())
	dbPath := filepath.Join(t.TempDir(), "custom.db")
	db, err := openDatabase(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p := accessPolicy{db: db, maxBytes: 4096, adminHash: protocol.TokenHash(token), lifetime: ctx}
	h, err := routes(data, p)
	if err != nil {
		t.Fatal(err)
	}
	first := publishFile(t, data, "1.0.0", "first")
	draft, err := json.Marshal(map[string]any{"target": "s3", "s3": opts})
	if err != nil {
		t.Fatal(err)
	}
	state := storageRequest(t, h, token, storage.State{}, "", "")
	state = storageRequest(t, h, token, state, "check", string(draft))
	if !state.Connected || state.Pending != 1 || state.Active.Bucket != "" || state.S3 != opts {
		t.Fatalf("preview: %+v", state)
	}
	if err := Run(ctx, []string{"migrate-s3", "-data", string(data), "-db", dbPath, "-dry-run"}); err != nil {
		t.Fatal(err)
	}
	if w := adminRequest(h, "POST", storageAPI+"/activate", token, state.Revision, ""); w.Code != 409 {
		t.Fatal(w.Code)
	}
	state = storageRequest(t, h, token, state, "migrate", "")
	if state.Failed+state.Pending != 0 || state.Verified != 1 || state.Active.Bucket != "" {
		t.Fatal(state)
	}
	// A new HTTP upload between verification and activation must stay accessible.
	path := adminReleases + "/app/2.0.0"
	if w := adminRequest(h, "PUT", path, token, "", "second"); w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	state = storageRequest(t, h, token, state, "activate", "")
	if state.Pending != 1 || state.Active.Bucket != "" {
		t.Fatal(state)
	}
	state = storageRequest(t, h, token, state, "migrate", "")
	if state.Verified != 2 || state.Active.Bucket != "" {
		t.Fatal(state)
	}
	state = storageRequest(t, h, token, state, "activate", "")
	if state.Active != opts || state.Phase != "activated" {
		t.Fatal(state)
	}
	if w := adminRequest(h, "GET", adminReleases+"/"+first.Name+"/"+first.Version, token, "", ""); w.Code != 200 || w.Body.String() != "first" {
		t.Fatal(w.Code, w.Body)
	}
	if w := adminRequest(h, "PUT", adminReleases+"/app/3.0.0", token, "", "remote"); w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	if _, err := os.Stat(data.Path("app", "3.0.0")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "asset")
	if err := os.WriteFile(path, []byte("third"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, []string{"publish", "-db", dbPath, "-data", string(data), "-file", path, "app@4.0.0"}); err != nil {
		t.Fatal(err)
	}
	restored, err := routes(data, p)
	if err != nil {
		t.Fatal(err)
	}
	state = storageRequest(t, restored, token, storage.State{}, "", "")
	if state.Active != opts {
		t.Fatal(state)
	}
	if w := adminRequest(restored, "GET", adminReleases+"/app/4.0.0", token, "", ""); w.Code != 200 || w.Body.String() != "third" {
		t.Fatal(w.Code, w.Body)
	}
	state = storageRequest(t, restored, token, state, "check", `{"target":"disk"}`)
	if state.Total != 4 || state.Pending != 2 || state.Verified != 2 || state.Failed+state.Conflicts != 0 {
		t.Fatal(state)
	}
	if w := adminRequest(restored, "POST", storageAPI+"/activate", token, state.Revision, ""); w.Code != 409 {
		t.Fatal(w.Code)
	}
	state = storageRequest(t, restored, token, state, "migrate", "")
	if state.Verified != 4 || state.Active != opts || state.Pending+state.Conflicts+state.Failed != 0 {
		t.Fatal(state)
	}
	state = storageRequest(t, restored, token, state, "check", `{"target":"disk"}`)
	if state.Verified != 4 || state.Pending != 0 {
		t.Fatal(state)
	}
	state = storageRequest(t, restored, token, state, "activate", "")
	if state.Active.Bucket != "" || state.S3 != opts {
		t.Fatal(state)
	}
	if w := adminRequest(restored, "GET", adminReleases, token, "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "4.0.0") {
		t.Fatal(w.Code, w.Body)
	}
}
