package main

import (
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func readerEntry(name, token, component string) string {
	return fmt.Sprintf("%s:\n  token_sha256: %q\n  components: [%s]\n", name, tokenHash(token), component)
}

func TestReadPermissions(t *testing.T) {
	s := store(t.TempDir())
	first := publishFile(t, s, "1.0.0", "first")
	second := publishFile(t, s, "2.0.0", "second")
	image, err := s.publish(release{Name: "web", Version: "1.0.0", Image: "web:1", ImageID: "sha256:" + strings.Repeat("c", 64)}, func(w io.Writer) error {
		_, err := io.WriteString(w, "archive")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	apiToken := strings.Repeat("a", 64)
	webToken := strings.Repeat("b", 64)
	pushToken := strings.Repeat("d", 64)
	shared := strings.Repeat("e", 64)
	policy := testPolicy(t, map[string]clientPermissions{
		"api-vps": {TokenHash: tokenHash(apiToken), Read: []string{"app"}},
		"web-vps": {TokenHash: tokenHash(webToken), Read: []string{"web"}},
		"ci":      {TokenHash: tokenHash(pushToken), Write: []string{"web"}},
	})
	h, err := s.routes(policy)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(h)
	defer server.Close()
	c, err := newClient(server.URL, apiToken, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = server.Client().Transport

	all, err := c.list(t.Context())
	if err != nil || len(all) != 2 || all[0] != second || all[1] != first {
		t.Fatal(all, err)
	}
	c.token = webToken
	all, err = c.list(t.Context())
	if err != nil || len(all) != 1 || all[0] != image {
		t.Fatal(all, err)
	}

	request := func(method, path, token string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, rec.Code, want)
		}
		if !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("cacheable response")
		}
		return rec.Body.String()
	}
	const app = "/v1/files/app/1.0.0"
	const web = "/v1/files/web/1.0.0"
	if request("GET", app, apiToken, 200) != "first" || request("GET", web, webToken, 200) != "archive" {
		t.Fatal("incorrect download")
	}
	request("GET", web, apiToken, 404)
	request("HEAD", web, apiToken, 404)
	request("GET", app, webToken, 404)
	request("GET", "/v1/files/%77eb/1.0.0", apiToken, 404)
	request("PUT", app, apiToken, 403)
	for _, token := range []string{"", shared, tokenHash(apiToken)} {
		request("GET", "/v1/releases", token, 401)
		request("GET", app, token, 401)
	}

	// Change access while the server is running, including after a catalog lookup.
	request("GET", app, pushToken, 404)
	changeDB(t, policy, adminChange{Action: "update", Name: "api-vps", Read: []string{"web"}})
	changeDB(t, policy, adminChange{Action: "delete", Name: "web-vps"})
	request("GET", app, apiToken, 404)
	request("GET", web, apiToken, 200)
	request("GET", web, webToken, 401)
	changeDB(t, policy, adminChange{Action: "delete", Name: "api-vps"})
	request("GET", "/v1/releases", apiToken, 401)
	policy.db.Close()
	request("GET", web, apiToken, 503)
	request("GET", "/v1/releases", shared, 503)
}

func TestReaderConfig(t *testing.T) {
	token := randomToken()
	for _, data := range []string{
		readerEntry("a", token, "app") + readerEntry("b", token, "web"),
		readerEntry("a", token, ""),
		readerEntry("a", token, "../web"),
		readerEntry("a", token, "app") + "  fullCatalog: true",
		"a: {token_sha256: invalid, read: [app]}",
		"null",
	} {
		var clients map[string]clientPermissions
		err := importYAML(strings.NewReader(strings.ReplaceAll(data, "components:", "read:")), &clients)
		if err == nil && clients != nil && (accessPolicy{}).validateClients(clients) == nil {
			t.Fatal("invalid readers accepted")
		}
	}
}
