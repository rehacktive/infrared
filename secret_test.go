package main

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
)

func TestSecretPublication(t *testing.T) {
	key, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	var ciphertext bytes.Buffer
	writer, err := age.Encrypt(&ciphertext, key.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	payload := strings.Repeat("sample-token", 9000)
	if _, err := io.WriteString(writer, payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	s := store(t.TempDir())
	p := testPolicy(t, map[string]clientPermissions{
		"ci": {TokenHash: tokenHash(testToken), Read: []string{"app"}, Write: []string{"app"}},
	})
	adminToken := randomToken()
	p.maxBytes = 1 << 20
	p.adminHash = tokenHash(adminToken)
	h, err := s.routes(p)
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
	for _, invalid := range [][]byte{[]byte("token in chiaro"), []byte("age-encryption.org/v1\n-> fake\n"), ciphertext.Bytes()[:64]} {
		if code := adminPut(invalid); code != http.StatusBadRequest {
			t.Fatalf("invalid secret got %d", code)
		}
	}
	if code := adminPut(ciphertext.Bytes()); code != http.StatusCreated {
		t.Fatalf("secret upload got %d", code)
	}
	r, err := s.metadata("app", "1.0.0")
	if err != nil || !r.Secret {
		t.Fatalf("secret metadata: %v, %v", r, err)
	}
	c := testClient(t, s)
	dest := target{command: "install", out: filepath.Join(t.TempDir(), "app.age"), mode: 0644}
	if ok, err := c.apply(t.Context(), dest, r); err != nil || !ok {
		t.Fatalf("install: %v, %v", ok, err)
	}
	info, err := os.Stat(dest.out)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("secret permissions: %v, %v", info, err)
	}
	checkFile(t, dest.out, ciphertext.String())
	reader, err := age.Decrypt(bytes.NewReader(ciphertext.Bytes()), key)
	if err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(reader); err != nil || string(data) != payload {
		t.Fatalf("secret round trip: %v", err)
	}
	dest.mode = 0755
	if _, err := c.apply(t.Context(), dest, r); err == nil {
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
		if err := run(t.Context(), args); !errors.Is(err, errInvalidSecret) {
			t.Fatalf("plaintext accepted by %s: %v", args[0], err)
		}
	}
	if err := run(t.Context(), []string{"push", "-file", input, "app@1.0.1"}); err == nil {
		t.Fatal("omitting the secret flag bypassed the component policy")
	}
	if err := run(t.Context(), []string{"push", "-secret", dest.out, "app@1.0.1"}); err != nil {
		t.Fatal(err)
	}
	next, err := s.metadata("app", "1.0.1")
	if err != nil || !next.Secret || next.SHA256 != r.SHA256 {
		t.Fatalf("push metadata: %v %v", next, err)
	}
	for _, version := range []release{r, next} {
		if err := s.removeRelease(version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.publishFile(release{Name: "app", Version: "2.0.0"}, strings.NewReader("plaintext"), nil); !errors.Is(err, errSecretType) {
		t.Fatalf("secret downgrade: %v", err)
	}
}

func TestSecretTypeMigration(t *testing.T) {
	s := store(t.TempDir())
	publishFile(t, s, "1.0.0", "public configuration")
	// Simulate a component created before the type marker was introduced.
	if err := os.Remove(filepath.Join(string(s), "app", ".infrared-type")); err != nil {
		t.Fatal(err)
	}
	stage := t.TempDir()
	if err := lockSecretType(filepath.Join(string(s), "app"), stage, true); !errors.Is(err, errSecretType) {
		t.Fatalf("converted historical public data to Secret: %v", err)
	}
	publishFile(t, s, "2.0.0", "updated configuration")
}
