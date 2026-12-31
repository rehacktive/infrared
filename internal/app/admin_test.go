package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/storage"
)

const adminAPI = "/admin/api/clients"

func adminRequest(h http.Handler, method, path, token, match, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if match != "" {
		r.Header.Set("If-Match", match)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAdminOptIn(t *testing.T) {
	s := storage.Disk(t.TempDir())
	p := testPolicy(t, nil)
	h, err := routes(s, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/admin/", adminAPI} {
		if w := adminRequest(h, "GET", path, "", "", ""); w.Code != 404 {
			t.Fatalf("admin active by default at %s", path)
		}
	}
	t.Setenv("INFRARED_ADMIN_TOKEN", "")
	if err := Run(t.Context(), []string{"serve", "-web", "-listen", "invalid"}); err == nil || !strings.Contains(err.Error(), "INFRARED_ADMIN_TOKEN") {
		t.Fatalf("missing admin token: %v", err)
	}
	token := protocol.RandomToken()
	t.Setenv("INFRARED_ADMIN_TOKEN", token)
	if strings.Contains(strings.Join(agent.ToolEnvironment(), "\n"), token) {
		t.Fatal("admin token exposed to external tools")
	}
	changeDB(t, p, adminChange{Action: "import", imported: map[string]clientPermissions{"vps": {TokenHash: protocol.TokenHash(token), Read: []string{"app"}}}})
	p.adminHash = protocol.TokenHash(token)
	if _, err := routes(s, p); err == nil {
		t.Fatal("shared admin and client token accepted")
	}
}

func TestAdminClientLifecycle(t *testing.T) {
	s := storage.Disk(t.TempDir())
	publishFile(t, s, "1.0.0", "build")
	admin := protocol.RandomToken()
	p := testPolicy(t, nil)
	p.web = true
	p.adminHash = protocol.TokenHash(admin)
	h, err := routes(s, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/admin/", "/admin/admin.js", "/admin/admin.css", "/admin/i18n.js", "/admin/releases.js", "/admin/status.js", "/admin/install.js", "/admin/age-worker.js"} {
		w := adminRequest(h, "GET", path, "", "", "")
		if w.Code != 200 || w.Body.Len() == 0 || w.Header().Get("Content-Security-Policy") == "" {
			t.Fatalf("asset %s: %d", path, w.Code)
		}
	}
	check := func(method, path, token string, want int) {
		t.Helper()
		w := adminRequest(h, method, path, token, "", "")
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, want)
		}
	}
	check("GET", adminAPI, "", 401)
	check("POST", adminAPI, "", 401)
	check("GET", "/v1/releases", admin, 401)
	var match string
	api := func(body string, want int) adminSnapshot {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		w := adminRequest(h, method, adminAPI, admin, match, body)
		if w.Code != want {
			t.Fatalf("admin: got %d, want %d", w.Code, want)
		}
		var state adminSnapshot
		if want == 200 {
			if strings.Contains(w.Body.String(), "token_sha256") || strings.Contains(w.Body.String(), admin) || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("unsafe admin response")
			}
			if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil || state.Revision == "" {
				t.Fatal("invalid snapshot")
			}
			match = state.Revision
		}
		return state
	}
	if api("", 200).Catalog["app"] != "Build" {
		t.Fatal("missing component")
	}
	create := `{"action":"create","name":"vps","read":["app"],"write":["worker"]}`
	first := api(create, 200).Token
	if !protocol.ValidDigest.MatchString(first) {
		t.Fatal("missing generated token")
	}
	var path, hash string
	var id int
	var table string
	if err := p.db.QueryRow("PRAGMA database_list").Scan(&id, &table, &path); err != nil {
		t.Fatal(err)
	}
	if err := p.db.QueryRow("SELECT token_sha256 FROM clients WHERE name='vps'").Scan(&hash); err != nil || hash != protocol.TokenHash(first) {
		t.Fatal("invalid saved credentials")
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("permissions must be private")
	}
	check("GET", adminAPI, first, 401)
	check("POST", adminAPI, first, 401)
	check("GET", "/v1/files/app/1.0.0", first, 200)
	check("PUT", "/v1/files/app/2.0.0", first, 403)
	if api("", 200).Token != "" {
		t.Fatal("token disclosed on reload")
	}
	for _, bad := range []string{create, `{"action":"update","name":"vps","read":["../bad"]}`, `{"action":"update","name":"vps"}`, `{"action":"delete","name":"vps","unknown":true}`, `{"action":"delete","name":"vps"} {}`} {
		api(bad, 400)
	}
	check("GET", "/v1/files/app/1.0.0", first, 200)
	if api(`{"action":"update","name":"vps","write":["app"]}`, 200).Token != "" {
		t.Fatal("update returned a token")
	}
	check("GET", "/v1/files/app/1.0.0", first, 404)
	rotated := api(`{"action":"rotate","name":"vps"}`, 200)
	if !protocol.ValidDigest.MatchString(rotated.Token) || strings.Join(rotated.Clients["vps"].Write, ",") != "app" {
		t.Fatal("rotation lost permissions")
	}
	check("GET", "/v1/releases", first, 401)
	check("GET", "/v1/releases", rotated.Token, 200)
	api(`{"action":"delete","name":"vps"}`, 200)
	check("GET", "/v1/releases", rotated.Token, 401)
	if len(api("", 200).Clients) != 0 {
		t.Fatal("client still present")
	}
}

func TestAdminConcurrentChanges(t *testing.T) {
	admin := protocol.RandomToken()
	p := testPolicy(t, nil)
	p.web = true
	p.adminHash = protocol.TokenHash(admin)
	h, err := routes(storage.Disk(t.TempDir()), p)
	if err != nil {
		t.Fatal(err)
	}
	create := `{"action":"create","name":"vps","read":["app"]}`
	if w := adminRequest(h, "POST", adminAPI, admin, "", create); w.Code != 412 {
		t.Fatal("missing precondition accepted")
	}
	match := adminRequest(h, "GET", adminAPI, admin, "", "").Header().Get("ETag")
	results := make(chan int, 2)
	for range 2 {
		go func() {
			results <- adminRequest(h, "POST", adminAPI, admin, match, create).Code
		}()
	}
	a, b := <-results, <-results
	if !(a == 200 && b == 412 || b == 200 && a == 412) {
		t.Fatalf("concurrent saves: %d, %d", a, b)
	}
	p.db.Close()
	if w := adminRequest(h, "GET", adminAPI, admin, "", ""); w.Code != 503 {
		t.Fatal("closed database not reported")
	}
}
