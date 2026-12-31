package app

import (
	"bytes"
	"errors"
	"io"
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

func encryptedSecret(t *testing.T, key *age.X25519Identity, payload string) []byte {
	t.Helper()
	var ciphertext bytes.Buffer
	writer, err := age.Encrypt(&ciphertext, key.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(writer, payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return ciphertext.Bytes()
}

func testIdentity(t *testing.T) *age.X25519Identity {
	t.Helper()
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "age.key")
	if err := os.WriteFile(path, []byte(key.String()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INFRARED_AGE_KEY_FILE", path)
	return key
}

func TestSecretPublication(t *testing.T) {
	key := testIdentity(t)
	payload := strings.Repeat("sample-token", 9000)
	ciphertext := encryptedSecret(t, key, payload)

	s := storage.Disk(t.TempDir())
	p := testPolicy(t, map[string]clientPermissions{
		"ci": {TokenHash: protocol.TokenHash(testToken), Read: []string{"app"}, Write: []string{"app"}},
	})
	adminToken := protocol.RandomToken()
	p.maxBytes = 1 << 20
	p.adminHash = protocol.TokenHash(adminToken)
	h, err := routes(s, p)
	if err != nil {
		t.Fatal(err)
	}
	adminPut := func(body []byte) int {
		req := httptest.NewRequest("PUT", adminReleases+"/app/1.0.0", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+adminToken)
		req.Header.Set("X-Infrared-Type", "secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	for _, invalid := range [][]byte{[]byte("token in chiaro"), []byte("age-encryption.org/v1\n-> fake\n"), ciphertext[:64]} {
		if code := adminPut(invalid); code != http.StatusBadRequest {
			t.Fatalf("invalid secret got %d", code)
		}
	}
	if code := adminPut(ciphertext); code != http.StatusCreated {
		t.Fatalf("secret upload got %d", code)
	}
	r, err := s.Metadata("app", "1.0.0")
	if err != nil || !r.Secret {
		t.Fatalf("secret metadata: %v, %v", r, err)
	}
	c := testClient(t, s)
	dest := agent.Target{Command: "install", Out: filepath.Join(t.TempDir(), "app.token"), Mode: 0644}
	if ok, err := c.Apply(t.Context(), dest, r); err != nil || !ok {
		t.Fatalf("install: %v, %v", ok, err)
	}
	info, err := os.Stat(dest.Out)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("secret permissions: %v, %v", info, err)
	}
	checkFile(t, dest.Out, payload)
	checkFile(t, filepath.Join(s.Path("app", r.Version), "blob"), string(ciphertext))
	if changed, err := c.Apply(t.Context(), dest, r); err != nil || changed {
		t.Fatalf("unchanged secret: %v, %v", changed, err)
	}
	if err := os.WriteFile(dest.Out, []byte(strings.Repeat("X", len(payload))), 0600); err != nil {
		t.Fatal(err)
	}
	if changed, err := c.Apply(t.Context(), dest, r); err != nil || !changed {
		t.Fatalf("repair local changes: %v, %v", changed, err)
	}
	checkFile(t, dest.Out, payload)
	keyPath := os.Getenv("INFRARED_AGE_KEY_FILE")
	t.Setenv("INFRARED_AGE_KEY_FILE", filepath.Join(t.TempDir(), "missing.key"))
	if _, err := c.Apply(t.Context(), dest, r); !errors.Is(err, agent.ErrSecretKey) {
		t.Fatalf("missing key: %v", err)
	}
	testIdentity(t)
	if _, err := c.Apply(t.Context(), dest, r); !errors.Is(err, agent.ErrSecretDecrypt) {
		t.Fatalf("wrong key: %v", err)
	}
	t.Setenv("INFRARED_AGE_KEY_FILE", keyPath)
	if err := os.Chmod(keyPath, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Apply(t.Context(), dest, r); !errors.Is(err, agent.ErrSecretKey) {
		t.Fatalf("insecure identity permissions: %v", err)
	}
	if err := os.Chmod(keyPath, 0600); err != nil {
		t.Fatal(err)
	}
	checkFile(t, dest.Out, payload)
	dest.Mode = 0755
	if _, err := c.Apply(t.Context(), dest, r); err == nil {
		t.Fatal("allowed executable secret")
	}
	server := httptest.NewServer(h)
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	t.Setenv("INFRARED_PUSH_TOKEN", testToken)
	input := filepath.Join(t.TempDir(), "plaintext.age")
	if err := os.WriteFile(input, []byte("example-plaintext"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"publish", "-data", string(s), "-secret", input, "app@1.0.1"},
		{"push", "-secret", input, "app@1.0.1"},
	} {
		if err := Run(t.Context(), args); !errors.Is(err, secrets.ErrInvalidSecret) {
			t.Fatalf("plaintext accepted by %s: %v", args[0], err)
		}
	}
	if err := Run(t.Context(), []string{"push", "-file", input, "app@1.0.1"}); err == nil {
		t.Fatal("omitting the secret flag bypassed the component policy")
	}
	if err := os.WriteFile(input, ciphertext, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Run(t.Context(), []string{"push", "-secret", input, "app@1.0.1"}); err != nil {
		t.Fatal(err)
	}
	next, err := s.Metadata("app", "1.0.1")
	if err != nil || !next.Secret || next.SHA256 != r.SHA256 {
		t.Fatalf("push metadata: %v %v", next, err)
	}
	for _, version := range []protocol.Release{r, next} {
		if err := s.RemoveRelease(version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.PublishFile(protocol.Release{Name: "app", Version: "2.0.0"}, strings.NewReader("plaintext"), nil); !errors.Is(err, secrets.ErrSecretType) {
		t.Fatalf("secret downgrade: %v", err)
	}
}

func TestSecretTypeMigration(t *testing.T) {
	s := storage.Disk(t.TempDir())
	publishFile(t, s, "1.0.0", "public configuration")
	// Simulate a component created before the type marker was introduced.
	if err := os.Remove(filepath.Join(string(s), "app", ".infrared-type")); err != nil {
		t.Fatal(err)
	}
	stage := t.TempDir()
	if err := storage.LockSecretType(filepath.Join(string(s), "app"), stage, protocol.Release{Secret: true}); !errors.Is(err, secrets.ErrSecretType) {
		t.Fatalf("converted historical public data to Secret: %v", err)
	}
	publishFile(t, s, "2.0.0", "updated configuration")
}

func TestAgentDecryptsBeforeActivation(t *testing.T) {
	s := activationCLI(t, "systemctl", `
[ "$(/bin/cat "$OUTPUT")" = "$EXPECTED" ] || exit 3
[ -z "${INFRARED_AGE_KEY_FILE+x}" ]
echo "$*" >> "$CALLS"
`)
	key := testIdentity(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "token")
	t.Setenv("OUTPUT", out)
	t.Setenv("EXPECTED", "first")
	_, handler := agentHandler(t, s, agent.Config{Builds: []agent.BuildConfig{{
		Source: agent.Source{Name: "app"}, Out: out, Systemd: "api.service",
	}}})
	server := httptest.NewServer(handler)
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	once := func() error { return Run(t.Context(), []string{"agent", "-once"}) }
	publish := func(version string, data []byte) {
		t.Helper()
		if _, err := s.PublishFile(protocol.Release{Name: "app", Version: version, Secret: true}, bytes.NewReader(data), nil); err != nil {
			t.Fatal(err)
		}
	}
	first := encryptedSecret(t, key, "first")
	publish("1.0.0", first)
	for range 2 {
		if err := once(); err != nil {
			t.Fatal(err)
		}
	}
	restart := "--no-ask-password restart -- api.service\n"
	checkFile(t, out, "first")
	checkFile(t, os.Getenv("CALLS"), restart)
	publish("1.0.1", encryptedSecret(t, key, "first"))
	if err := once(); err != nil {
		t.Fatal(err)
	}
	checkFile(t, os.Getenv("CALLS"), restart)
	// Flip the final authentication tag of a multi-chunk message while
	// retaining a valid catalog checksum for the damaged ciphertext.
	bad := encryptedSecret(t, key, strings.Repeat("x", 100000))
	bad[len(bad)-1] ^= 1
	publish("1.0.2", bad)
	if err := once(); !errors.Is(err, agent.ErrSecretDecrypt) {
		t.Fatalf("corrupted secret: %v", err)
	}
	checkFile(t, out, "first")
	checkFile(t, os.Getenv("CALLS"), restart)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v %v", entries, err)
	}
	publish("1.0.3", encryptedSecret(t, key, "second"))
	t.Setenv("EXPECTED", "second")
	if err := once(); err != nil {
		t.Fatal(err)
	}
	checkFile(t, out, "second")
	checkFile(t, os.Getenv("CALLS"), strings.Repeat(restart, 2))
}
