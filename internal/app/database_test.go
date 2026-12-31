package app

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/storage"
)

var testToken = strings.Repeat("9", 64)

func testPolicy(t *testing.T, clients map[string]clientPermissions) accessPolicy {
	t.Helper()
	db, err := openDatabase(filepath.Join(t.TempDir(), "infrared.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p := accessPolicy{db: db, maxBytes: 4096}
	if len(clients) > 0 {
		changeDB(t, p, adminChange{Action: "import", imported: clients})
	}
	return p
}

func changeDB(t *testing.T, p accessPolicy, c adminChange) adminSnapshot {
	t.Helper()
	s, err := p.snapshot(t.Context(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err = p.snapshot(t.Context(), s.Revision, &c)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func importClients(t *testing.T, data string) accessPolicy {
	t.Helper()
	var clients map[string]clientPermissions
	if err := protocol.ImportYAML(strings.NewReader(data), &clients); err != nil {
		t.Fatal(err)
	}
	return testPolicy(t, clients)
}

func TestMigrationAndPersistence(t *testing.T) {
	admin := protocol.RandomToken()
	token := protocol.RandomToken()
	path := filepath.Join(t.TempDir(), "a ?# b.db")
	s := storage.Disk(t.TempDir())
	open := func() (accessPolicy, http.Handler) {
		t.Helper()
		db, err := openDatabase(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		p := accessPolicy{db: db, adminHash: protocol.TokenHash(admin), maxBytes: 100}
		h, err := routes(s, p)
		if err != nil {
			t.Fatal(err)
		}
		return p, h
	}
	p, h := open()
	if adminRequest(h, "GET", "/admin/", "", "", "").Code != 404 {
		t.Fatal("web UI exposed in API-only mode")
	}
	post := func(path, body string, want int) {
		t.Helper()
		w := adminRequest(h, "GET", adminAPI, admin, "", "")
		tag := w.Header().Get("ETag")
		w = adminRequest(h, "POST", path, admin, tag, body)
		if w.Code != want {
			t.Fatalf("%s: got %d want %d %s", path, w.Code, want, w.Body)
		}
		if strings.Contains(w.Body.String(), protocol.TokenHash(token)) {
			t.Fatal("hash disclosed")
		}
		if want != 200 && adminRequest(h, "GET", adminAPI, admin, "", "").Header().Get("ETag") != tag {
			t.Fatal("failed change advanced revision")
		}
	}
	post("/admin/api/import", "server: https://example.org", 400)
	yaml := "vps: {token_sha256: \"" + protocol.TokenHash(token) + "\", read: [app, web]}\nci: {token_sha256: \"" + protocol.TokenHash(testToken) + "\", write: [app]}"
	post("/admin/api/import", yaml, 200)
	post("/admin/api/import", yaml, 400)
	post(adminAPI+"/vps/import", "server: https://ignored.example\nbuilds: [{name: app, out: /srv/app, systemd: api}]\nimages: [{name: web, compose: {file: /opt/compose.yml, service: web}}]", 200)
	post(adminAPI, `{"action":"update","name":"vps","read":["app"]}`, 400)
	post(adminAPI, `{"action":"plan","name":"vps","config":{"images":[{"name":"unreadable"}]}}`, 400)
	post(adminAPI, `{"action":"plan","name":"vps","config":{"builds":[{"name":"app","out":"relative"}]}}`, 400)
	if err := p.db.Close(); err != nil {
		t.Fatal(err)
	}
	_, h = open()
	w := adminRequest(h, "GET", "/v1/config", token, "", "")
	var cfg agent.Config
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &cfg) != nil || len(cfg.Builds) != 1 || cfg.Builds[0].Systemd != "api" || len(cfg.Images) != 1 || cfg.Images[0].Compose.Service != "web" || strings.Contains(w.Body.String(), "ignored.example") {
		t.Fatal(w.Code, w.Body)
	}
	for _, secret := range []string{"", admin, protocol.RandomToken()} {
		if adminRequest(h, "GET", "/v1/config", secret, "", "").Code != 401 {
			t.Fatal("unauthorized config access")
		}
	}
	if w = adminRequest(h, "GET", "/v1/config?name=vps", testToken, "", ""); w.Code != 200 || strings.Contains(w.Body.String(), "/srv/app") {
		t.Fatal("cross-client config access")
	}
	if adminRequest(h, "PUT", "/v1/config", token, "", "{}").Code != 405 {
		t.Fatal("client changed configuration")
	}
	post(adminAPI, `{"action":"plan","name":"vps","config":{}}`, 200)
	if w = adminRequest(h, "GET", "/v1/config", token, "", ""); strings.TrimSpace(w.Body.String()) != "{}" {
		t.Fatal("failed to clear plan")
	}
}

func TestDatabaseRollback(t *testing.T) {
	p := testPolicy(t, nil)
	s, err := p.snapshot(context.Background(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.db.Exec("CREATE TRIGGER stop BEFORE INSERT ON clients WHEN NEW.name='bad' BEGIN SELECT RAISE(ABORT,'stop'); END")
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.snapshot(t.Context(), s.Revision, &adminChange{Action: "import", imported: map[string]clientPermissions{
		"good": {TokenHash: protocol.TokenHash(protocol.RandomToken()), Read: []string{"app"}},
		"bad":  {TokenHash: protocol.TokenHash(protocol.RandomToken()), Read: []string{"web"}},
	}})
	if err == nil {
		t.Fatal("transaction unexpectedly succeeded")
	}
	after, err := p.snapshot(t.Context(), "", nil)
	if err != nil || len(after.Clients) != 0 || after.Revision != s.Revision {
		t.Fatal("failed import did not roll back")
	}
}
