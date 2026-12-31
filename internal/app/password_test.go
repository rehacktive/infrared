package app

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/secrets"
	"infrared/internal/storage"
)

func TestPasswordSecretWorkflow(t *testing.T) {
	const pass = "test passphrase with spaces è"
	const payload = "sample data\x00\n"
	src := storage.Disk(t.TempDir())
	item, err := src.PublishPassword(protocol.Release{Name: "app", Version: "1.0.0"}, strings.NewReader(payload), pass)
	if err != nil {
		t.Fatal(err)
	}
	if !item.Secret || !item.PasswordProtected {
		t.Fatal("missing password metadata")
	}
	s := storage.Disk(t.TempDir())
	admin := protocol.RandomToken()
	p := testPolicy(t, map[string]clientPermissions{
		"ci": {TokenHash: protocol.TokenHash(testToken), Read: []string{"app"}, Write: []string{"app"}},
	})
	p.web = true
	p.adminHash = protocol.TokenHash(admin)
	h, err := routes(s, p)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	c, err := agent.NewClient(server.URL, testToken, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Push(t.Context(), src.Path(item.Name, item.Version), item); err != nil {
		t.Fatal(err)
	}
	items, err := c.List(t.Context())
	if err != nil || len(items) != 1 || items[0] != item {
		t.Fatalf("catalog: %v %v", items, err)
	}
	body, err := os.ReadFile(filepath.Join(s.Path(item.Name, item.Version), "blob"))
	if err != nil || bytes.Contains(body, []byte(payload)) || bytes.Contains(body, []byte(pass)) {
		t.Fatal("expected only encrypted content on the server", err)
	}
	out := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(out, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Apply(t.Context(), agent.Target{Command: "install", Out: out}, item); !errors.Is(err, secrets.ErrManualSecret) {
		t.Fatalf("agent accepted a password secret: %v", err)
	}
	if err := c.DownloadPassword(t.Context(), item, out, "incorrect"); !errors.Is(err, agent.ErrWrongPassword) {
		t.Fatalf("bad password: %v", err)
	}
	checkFile(t, out, "previous")
	if err := c.DownloadPassword(t.Context(), item, out, pass); err != nil {
		t.Fatal(err)
	}
	checkFile(t, out, payload)
	if info, err := os.Stat(out); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("download permissions: %v %v", info, err)
	}
	checkFile(t, filepath.Join(s.Path(item.Name, item.Version), "blob"), string(body))
	route := adminReleases + "/app/1.0.1"
	plan := `{"action":"plan","name":"ci","config":{"builds":[{"name":"app","out":"/etc/api/token"}]}}`
	if w := adminRequest(h, "POST", adminAPI, admin, "", plan); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), secrets.ErrManualSecret.Error()) {
		t.Fatalf("password secret in agent plan: %d %s", w.Code, w.Body)
	}
	upload := func(mode string, content []byte) int {
		req := httptest.NewRequest("PUT", route, bytes.NewReader(content))
		req.Header.Set("Authorization", "Bearer "+admin)
		req.Header.Set("X-Infrared-Type", mode)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	vps := encryptedSecret(t, key, payload)
	for _, invalid := range []struct {
		kind string
		data []byte
	}{
		{"secret-password", []byte(payload)}, {"secret-password", vps},
		{"secret", body}, {"secret", vps}, {"file", []byte(payload)},
	} {
		if code := upload(invalid.kind, invalid.data); code != http.StatusBadRequest {
			t.Fatalf("invalid mode %q got %d", invalid.kind, code)
		}
	}
	if code := upload("secret-password", body); code != http.StatusCreated {
		t.Fatalf("upload: %d", code)
	}
	if w := adminRequest(h, "POST", route+"/install", admin, "", `{"clients":["ci"],"sha256":"`+item.SHA256+`"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("agent rollout: %d %s", w.Code, w.Body)
	}
	if w := adminRequest(h, "POST", adminAPI+"/ci/updates/app", admin, "", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("manual update: %d %s", w.Code, w.Body)
	}
}
