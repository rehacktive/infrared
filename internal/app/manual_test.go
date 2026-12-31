package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/storage"
)

func TestManualUpdateWakesAgent(t *testing.T) {
	s := activationCLI(t, "docker", `
case "$1 $2" in
"image ls") if [ "$5" = "web:1.0.0" ]; then echo "$CACHED_ID"; elif [ -f "$CALLS.loaded" ]; then echo "$ID"; fi ;;
"compose -f")
  case "$4" in
    config) printf '{"services":{"frontend":{"image":"%s"}}}' "$INFRARED_IMAGE" ;;
    up) echo "up $INFRARED_IMAGE" >> "$CALLS" ;;
    *) exit 2 ;;
  esac ;;
"image load") echo load >> "$CALLS"; echo loaded > "$CALLS.loaded" ;;
*) exit 2 ;;
esac
`)
	id := "sha256:" + strings.Repeat("c", 64)
	t.Setenv("ID", id)
	cachedID := "sha256:" + strings.Repeat("a", 64)
	t.Setenv("CACHED_ID", cachedID)
	dir := t.TempDir()
	path := filepath.Join(dir, "app")
	other := filepath.Join(dir, "other")
	publishFile(t, s, "1.0.0", "first")
	add := func(r protocol.Release, content string) {
		t.Helper()
		if _, err := s.Publish(r, func(w io.Writer) error { _, err := io.WriteString(w, content); return err }); err != nil {
			t.Fatal(err)
		}
	}
	add(protocol.Release{Name: "other", Version: "1.0.0"}, "unchanged")
	cfg := agent.Config{Interval: "12h", Builds: []agent.BuildConfig{
		{Source: agent.Source{Name: "app"}, Out: path},
		{Source: agent.Source{Name: "other"}, Out: other},
	}, Images: []agent.ImageConfig{{Source: agent.Source{Name: "web", Version: "1.2.0"},
		Compose: &agent.ComposeConfig{File: filepath.Join(dir, "compose.yaml"), Service: "frontend"}}}}
	p := testPolicy(t, map[string]clientPermissions{"vps": {TokenHash: protocol.TokenHash(testToken), Read: []string{"app", "other", "web"}, Config: cfg}})
	admin := protocol.RandomToken()
	p.adminHash = protocol.TokenHash(admin)
	h, err := routes(s, p)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	c, err := agent.NewClient(server.URL, testToken, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- c.RunAgent(ctx, 12*time.Hour, false) }()
	waitFor := func(done func(*clientActivity) bool) {
		t.Helper()
		for {
			status, err := p.activities(ctx, time.Now().UnixMilli())
			if err != nil {
				t.Fatal(err)
			}
			if done(status["vps"]) {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal("manual update timed out")
			case err := <-stopped:
				t.Fatalf("agent stopped: %v", err)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	waitFor(func(a *clientActivity) bool { return len(a.Updates) == 3 })
	checkFile(t, path, "first")
	rev := adminRequest(h, "GET", adminAPI, admin, "", "").Header().Get("ETag")
	request := func(component, outcome, version, body string) {
		t.Helper()
		w := adminRequest(h, "POST", adminAPI+"/vps/updates/"+component, admin, rev, body)
		var m protocol.ManualUpdate
		if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &m) != nil || m.ID == "" {
			t.Fatal(w.Code, w.Body)
		}
		if w.Header().Get("ETag") == "" {
			t.Fatal("missing revision")
		}
		rev = w.Header().Get("ETag")
		waitFor(func(a *clientActivity) bool {
			for _, r := range a.Manual {
				if r.ID == m.ID && r.Finished > 0 {
					if r.Outcome != outcome || r.Version != version {
						t.Fatal(r)
					}
					return true
				}
			}
			return false
		})
	}
	publishFile(t, s, "2.0.0", "second")
	add(protocol.Release{Name: "other", Version: "2.0.0"}, "should not be installed")
	request("app", "updated", "2.0.0", "")
	checkFile(t, path, "second")
	request("app", "current", "2.0.0", "")
	initialRev := rev
	request("app", "updated", "1.0.0", `{"version":"1.0.0"}`)
	checkFile(t, path, "first")
	if rev == initialRev {
		t.Fatal("pin did not change revision")
	}
	if w := adminRequest(h, "POST", adminAPI+"/vps/updates/app", admin, initialRev, `{"version":""}`); w.Code != 412 {
		t.Fatal("stale edit", w.Code)
	}
	saved, err := c.FetchConfig(ctx, time.Hour)
	if err != nil || saved.Builds[0].Version != "1.0.0" || saved.Builds[0].Out != path || saved.Images[0].Version != "1.2.0" {
		t.Fatal(saved, err)
	}
	request("app", "current", "1.0.0", "")
	request("app", "updated", "2.0.0", `{"version":""}`)
	checkFile(t, path, "second")
	request("web", "failed", "1.2.0", "")
	add(protocol.Release{Name: "web", Version: "1.2.0", Image: "web:1.2.0", ImageID: id}, "archive")
	add(protocol.Release{Name: "web", Version: "2.0.0", Image: "web:2.0.0", ImageID: id}, "other archive")
	request("web", "updated", "1.2.0", "")
	add(protocol.Release{Name: "web", Version: "1.0.0", Image: "web:1.0.0", ImageID: cachedID}, "cached archive")
	request("web", "updated", "1.0.0", `{"version":"1.0.0"}`)
	request("web", "current", "1.0.0", `{"version":"1.0.0"}`)
	checkFile(t, os.Getenv("CALLS"), "load\nup web:1.2.0\nup web:1.0.0\n")
	saved, err = c.FetchConfig(ctx, time.Hour)
	if err != nil || saved.Builds[0].Version != "" || saved.Images[0].Version != "1.0.0" || saved.Images[0].Compose.Service != "frontend" {
		t.Fatal(saved, err)
	}
	checkFile(t, other, "unchanged")
	cancel()
	if err := <-stopped; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestManualUpdateScopeAndExpiry(t *testing.T) {
	ctx := t.Context()
	cfg := agent.Config{Images: []agent.ImageConfig{{Source: agent.Source{Name: "image"}}}}
	other := protocol.RandomToken()
	p := testPolicy(t, map[string]clientPermissions{
		"vps":   {TokenHash: protocol.TokenHash(testToken), Read: []string{"image", "untracked"}, Config: cfg},
		"other": {TokenHash: protocol.TokenHash(other), Read: []string{"image"}, Config: cfg},
	})
	admin := protocol.RandomToken()
	p.adminHash = protocol.TokenHash(admin)
	s := storage.Disk(t.TempDir())
	for _, r := range []protocol.Release{
		{Name: "image", Version: "1.0.0"},
		{Name: "image", Version: "2.0.0", Image: "web:2", ImageID: "sha256:" + strings.Repeat("f", 64)},
	} {
		if _, err := s.Publish(r, func(w io.Writer) error { _, err := io.WriteString(w, "test"); return err }); err != nil {
			t.Fatal(err)
		}
	}
	h, err := routes(s, p)
	if err != nil {
		t.Fatal(err)
	}
	rev := adminRequest(h, "GET", adminAPI, admin, "", "").Header().Get("ETag")
	path := adminAPI + "/vps/updates/"
	for _, tc := range []struct {
		token, component, match, body string
		code                          int
	}{
		{testToken, "image", rev, "", 401}, {other, "image", rev, "", 401}, {admin, "untracked", rev, "", 404},
		{admin, "image", rev, `{"version":"1.0.0"}`, 409},
		{admin, "image", rev, `{"version":"1.5.0"}`, 404},
		{admin, "image", rev, `{"version":null}`, 400},
		{admin, "image", rev, `{"version":"../"}`, 400},
		{admin, "image", "", "", 412}, {admin, "image", rev, `{"command":"ignored"}`, 400},
	} {
		if w := adminRequest(h, "POST", path+tc.component, tc.token, tc.match, tc.body); w.Code != tc.code {
			t.Fatal(tc.code, w.Code, w.Body)
		}
	}
	queue := func() protocol.ManualUpdate {
		t.Helper()
		updates, _, err := p.enqueue(ctx, []string{"vps"}, "image", rev, versionChoice{})
		if err != nil {
			t.Fatal(err)
		}
		return updates["vps"]
	}
	m := queue()
	if w := adminRequest(h, "POST", path+"image", admin, rev, `{"version":"2.0.0"}`); w.Code != 409 {
		t.Fatal("changed pending version", w.Code)
	}
	if queue().ID != m.ID {
		t.Fatal("duplicate queued request")
	}
	if _, err := p.claim(ctx, "other", protocol.TokenHash(other), cfg.Fingerprint()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("cross-client claim", err)
	}
	if _, err := p.claim(ctx, "vps", protocol.TokenHash(other), cfg.Fingerprint()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("invalid credentials", err)
	}
	if _, err := p.claim(ctx, "vps", protocol.TokenHash(testToken), protocol.TokenHash("old")); !errors.Is(err, protocol.ErrStale) {
		t.Fatal("old plan allowed", err)
	}
	if _, err := p.db.Exec("UPDATE manual_updates SET requested=1"); err != nil {
		t.Fatal(err)
	}
	claim := func() (protocol.ManualUpdate, error) {
		return p.claim(ctx, "vps", protocol.TokenHash(testToken), cfg.Fingerprint())
	}
	if _, err := claim(); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("expired request accepted", err)
	}
	next := queue()
	if next.ID == m.ID {
		t.Fatal("expired request reused")
	}
	if got, err := claim(); err != nil || got.ID != next.ID {
		t.Fatal(got, err)
	}
	if queue().ID != next.ID {
		t.Fatal("duplicate running request")
	}
	if _, err := claim(); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("duplicate delivery", err)
	}
	changeDB(t, p, adminChange{Action: "plan", Name: "vps", Config: &agent.Config{}})
	status, err := p.activities(ctx, time.Now().UnixMilli())
	if err != nil || len(status["vps"].Manual) != 0 {
		t.Fatal("pending command survived plan change", err)
	}
}
