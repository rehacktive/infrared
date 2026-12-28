package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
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
	s := store(t.TempDir())
	path := writeYAML(t, "{}")
	p := accessPolicy{clients: path, maxBytes: 1024}
	h, err := s.routes("", p)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/admin/", adminAPI} {
		if w := adminRequest(h, "GET", path, "", "", ""); w.Code != 404 {
			t.Fatalf("admin active by default at %s", path)
		}
	}
	t.Setenv("INFRARED_ADMIN_TOKEN", "")
	if err := run(t.Context(), []string{"serve", "-web", "-clients", path, "-listen", "invalid"}); err == nil || !strings.Contains(err.Error(), "INFRARED_ADMIN_TOKEN") {
		t.Fatalf("missing admin token: %v", err)
	}
	token := randomToken()
	t.Setenv("INFRARED_ADMIN_TOKEN", token)
	if err := run(t.Context(), []string{"serve", "-web", "-listen", "invalid"}); err == nil || !strings.Contains(err.Error(), "-clients") {
		t.Fatalf("missing clients file: %v", err)
	}
	if strings.Contains(strings.Join(toolEnvironment(), "\n"), token) {
		t.Fatal("admin token exposed to external tools")
	}
	p.adminHash = tokenHash(token)
	p.clients = writeYAML(t, "vps: {read: [app], token_sha256: \""+p.adminHash+"\"}")
	if _, err := s.routes("", p); err == nil {
		t.Fatal("shared admin and client token accepted")
	}
}

func TestAdminClientLifecycle(t *testing.T) {
	s := store(t.TempDir())
	publishFile(t, s, "1.0.0", "build")
	admin := randomToken()
	p := accessPolicy{clients: writeYAML(t, "{}"), adminHash: tokenHash(admin), maxBytes: 1024}
	h, err := s.routes("", p)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/admin/", "/admin/admin.js", "/admin/admin.css"} {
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
	if !validDigest.MatchString(first) {
		t.Fatal("missing generated token")
	}
	data, err := os.ReadFile(p.clients)
	if err != nil || strings.Contains(string(data), first) || !strings.Contains(string(data), tokenHash(first)) {
		t.Fatal("invalid saved credentials")
	}
	if info, err := os.Stat(p.clients); err != nil || info.Mode().Perm() != 0600 {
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
	checkFile(t, p.clients, string(data))
	if api(`{"action":"update","name":"vps","write":["app"]}`, 200).Token != "" {
		t.Fatal("update returned a token")
	}
	check("GET", "/v1/files/app/1.0.0", first, 404)
	rotated := api(`{"action":"rotate","name":"vps"}`, 200)
	if !validDigest.MatchString(rotated.Token) || strings.Join(rotated.Clients["vps"].Write, ",") != "app" {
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
	admin := randomToken()
	p := accessPolicy{clients: writeYAML(t, "{}"), adminHash: tokenHash(admin), maxBytes: 1024}
	h, err := store(t.TempDir()).routes("", p)
	if err != nil {
		t.Fatal(err)
	}
	create := `{"action":"create","name":"vps","read":["app"]}`
	if w := adminRequest(h, "POST", adminAPI, admin, "", create); w.Code != 412 {
		t.Fatal("missing precondition accepted")
	}
	results := make(chan int, 2)
	for range 2 {
		go func() {
			results <- adminRequest(h, "POST", adminAPI, admin, revision([]byte("{}")), create).Code
		}()
	}
	a, b := <-results, <-results
	if !(a == 200 && b == 412 || b == 200 && a == 412) {
		t.Fatalf("concurrent saves: %d, %d", a, b)
	}
	if err := os.WriteFile(p.clients, []byte("broken: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if w := adminRequest(h, "POST", adminAPI, admin, revision([]byte("broken: [")), create); w.Code != 503 {
		t.Fatal("accepted invalid file")
	}
	checkFile(t, p.clients, "broken: [")
}
