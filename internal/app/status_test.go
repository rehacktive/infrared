package app

import (
	"database/sql"
	"encoding/json"
	"net/http"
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

func TestActivityUpgradeAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "existing.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`CREATE TABLE clients(name TEXT PRIMARY KEY, token_sha256 TEXT UNIQUE, settings TEXT NOT NULL);
		CREATE TABLE state(id INTEGER PRIMARY KEY, revision TEXT NOT NULL);
		INSERT INTO state VALUES(1,'old');`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO clients VALUES('vps',?, '{"read":["app"]}')`, protocol.TokenHash(testToken)); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	open := func() accessPolicy {
		t.Helper()
		db, err := openDatabase(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return accessPolicy{db: db, maxBytes: 1024}
	}
	p := open()
	h, err := routes(storage.Disk(t.TempDir()), p)
	if err != nil {
		t.Fatal(err)
	}
	for _, report := range []string{
		`{"name":"app","kind":"install","version":"1.0.0","stage":"ok"}`,
		`{"name":"app","kind":"install","version":"2.0.0","stage":"install","error":"failed"}`,
	} {
		if w := adminRequest(h, "POST", "/v1/status", testToken, "", report); w.Code != 204 {
			t.Fatal(w.Code, w.Body)
		}
	}
	if err := p.db.Close(); err != nil {
		t.Fatal(err)
	}
	p = open()
	state, err := p.snapshot(t.Context(), "", nil)
	if err != nil || state.Revision != `"old"` || len(state.Clients["vps"].Read) != 1 {
		t.Fatal("configuration changed on upgrade", err)
	}
	clients, err := p.activities(t.Context(), time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	vps := clients["vps"]
	if vps == nil || vps.Seen == 0 || len(vps.Errors) != 1 || len(vps.Updates) != 1 || vps.Updates[0].Installed != "1.0.0" {
		t.Fatal("lost activity on restart")
	}
}

func TestActivityIsolationAndRetention(t *testing.T) {
	s := storage.Disk(t.TempDir())
	p := testPolicy(t, map[string]clientPermissions{
		"vps": {TokenHash: protocol.TokenHash(testToken), Read: []string{"app"}},
		"ci":  {TokenHash: protocol.TokenHash(protocol.RandomToken()), Write: []string{"app"}},
	})
	admin := protocol.RandomToken()
	p.adminHash = protocol.TokenHash(admin)
	h, err := routes(s, p)
	if err != nil {
		t.Fatal(err)
	}
	const api = "/admin/api/status"
	const path = "/v1/status"
	check := func(method, path, token, body string, want int) string {
		t.Helper()
		w := adminRequest(h, method, path, token, "", body)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d %s", method, path, w.Code, want, w.Body)
		}
		return w.Body.String()
	}
	state := func() map[string]*clientActivity {
		t.Helper()
		var result struct{ Clients map[string]*clientActivity }
		body := check("GET", api, admin, "", 200)
		if err := json.Unmarshal([]byte(body), &result); err != nil {
			t.Fatal(err)
		}
		return result.Clients
	}
	check("GET", api, testToken, "", 401)
	check("POST", path, admin, "{}", 401)
	check("GET", "/v1/config", protocol.RandomToken(), "", 401)
	if got := state(); len(got) != 2 || got["vps"].Seen != 0 || got["ci"].Seen != 0 {
		t.Fatal(got)
	}
	before, err := p.snapshot(t.Context(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	check("GET", "/v1/config?poll_ms=60000", testToken, "", 200)
	a := state()["vps"]
	if a.Seen <= 0 || !a.Online || len(a.Updates) != 0 {
		t.Fatal(a)
	}
	for _, tc := range []struct {
		age    int64
		online bool
	}{{170000, true}, {181000, false}} {
		got, err := p.activities(t.Context(), a.Seen+tc.age)
		if err != nil || got["vps"].Online != tc.online {
			t.Fatal(tc, err)
		}
	}
	for _, bad := range []string{
		`{"client":"ci","stage":"ok","kind":"install","name":"app","version":"1.0.0"}`,
		`{"stage":"ok","kind":"install","name":"app","version":"bad"}`,
		`{"stage":"ok","kind":"install","name":"app","version":"1.0.0","error":"unexpected"}`,
		`{"stage":"ok","kind":"install","name":"app","version":"1.0.0","seen":42}`,
		`{"stage":"config","error":"` + strings.Repeat("x", 1025) + `"}`,
	} {
		check("POST", path, testToken, bad, 400)
	}
	check("POST", path, testToken, `{"stage":"ok","kind":"install","name":"web","version":"1.0.0"}`, 403)
	check("POST", path, testToken, `{"stage":"ok","kind":"install","name":"app","version":"1.0.0"}`, 204)
	for range 21 {
		check("POST", path, testToken, `{"stage":"install","kind":"install","name":"app","version":"2.0.0","error":"failed"}`, 204)
	}
	a = state()["vps"]
	if len(a.Updates) != 1 || a.Updates[0].Installed != "1.0.0" || a.Updates[0].Version != "2.0.0" || len(a.Errors) != 20 {
		t.Fatal(a)
	}
	check("POST", path, testToken, `{"stage":"ok","kind":"install","name":"app","version":"2.0.0"}`, 204)
	a = state()["vps"]
	if a.Updates[0].Error != "" || a.Updates[0].Installed != "2.0.0" || len(a.Errors) != 20 || state()["ci"].Seen != 0 {
		t.Fatal(a)
	}
	if _, err := p.snapshot(t.Context(), before.Revision, &adminChange{Action: "delete", Name: "vps"}); err != nil {
		t.Fatal("reports changed config revision", err)
	}
	check("POST", path, testToken, "{}", 401)
	changeDB(t, p, adminChange{Action: "create", Name: "vps", Read: []string{"app"}})
	a = state()["vps"]
	if a.Seen != 0 || len(a.Updates) != 0 || len(a.Errors) != 0 {
		t.Fatal("stale data after client recreation")
	}
}

func TestAgentReportsFailedActivationAndRecovery(t *testing.T) {
	s := activationCLI(t, "systemctl", `[ "$FAIL" = "no" ]`)
	publishFile(t, s, "1.0.0", "first")
	out := filepath.Join(t.TempDir(), "app")
	p, h := agentHandler(t, s, agent.Config{Builds: []agent.BuildConfig{{Source: agent.Source{Name: "app"}, Out: out, Systemd: "api.service"}}})
	server := httptest.NewServer(h)
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	read := func() *clientActivity {
		t.Helper()
		got, err := p.activities(t.Context(), time.Now().UnixMilli())
		if err != nil || len(got["vps"].Updates) != 1 {
			t.Fatalf("missing report: %v %v", got, err)
		}
		return got["vps"]
	}
	t.Setenv("FAIL", "yes")
	args := []string{"agent", "-once"}
	if err := Run(t.Context(), args); err == nil {
		t.Fatal("expected activation failure")
	}
	a := read()
	if !a.Online || len(a.Errors) != 1 || a.Errors[0].Stage != "activate" || a.Updates[0].Installed != "1.0.0" {
		t.Fatal(a)
	}
	t.Setenv("FAIL", "no")
	if err := Run(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	if a = read(); a.Updates[0].Stage != "ok" || len(a.Errors) != 1 {
		t.Fatal(a)
	}
	publishFile(t, s, "2.0.0", "new")
	if err := os.WriteFile(filepath.Join(s.Path("app", "2.0.0"), "blob"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Run(t.Context(), args); err == nil {
		t.Fatal("expected failure")
	}
	a = read()
	if a.Updates[0].Installed != "1.0.0" || a.Updates[0].Version != "2.0.0" || a.Errors[0].Stage != "install" {
		t.Fatal(a)
	}
	checkFile(t, out, "first")
}

func TestReportFailureDoesNotFailInstall(t *testing.T) {
	s := storage.Disk(t.TempDir())
	publishFile(t, s, "1.0.0", "first")
	out := filepath.Join(t.TempDir(), "app")
	_, h := agentHandler(t, s, agent.Config{Builds: []agent.BuildConfig{{Source: agent.Source{Name: "app"}, Out: out}}})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/status" {
			w.WriteHeader(503)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	if err := Run(t.Context(), []string{"agent", "-once"}); err != nil {
		t.Fatal(err)
	}
	checkFile(t, out, "first")
}
