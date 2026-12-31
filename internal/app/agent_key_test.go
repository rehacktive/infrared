package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/storage"
)

func TestAgentAgeRegistration(t *testing.T) {
	s := storage.Disk(t.TempDir())
	p, h := agentHandler(t, s, agent.Config{})
	server := httptest.NewServer(h)
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	keyFile := filepath.Join(t.TempDir(), "private", "age.key")
	t.Setenv("INFRARED_AGE_KEY_FILE", keyFile)

	start := func() {
		t.Helper()
		if err := Run(t.Context(), []string{"agent", "-once"}); err != nil {
			t.Fatal(err)
		}
	}
	publicKey := func() string {
		t.Helper()
		data, err := p.activities(t.Context(), time.Now().UnixMilli())
		if err != nil || data["vps"] == nil {
			t.Fatalf("status: %v %v", data, err)
		}
		return data["vps"].AgePublicKey
	}
	if publicKey() != "" {
		t.Fatal("key present before enrollment")
	}
	start()
	info, err := os.Stat(keyFile)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("private key mode: %v %v", info, err)
	}
	data, err := os.ReadFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := age.ParseX25519Identity(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal("invalid identity")
	}
	key := identity.Recipient().String()
	if publicKey() != key {
		t.Fatal("server did not register the agent's public key")
	}
	start()
	checkFile(t, keyFile, string(data))
	if publicKey() != key {
		t.Fatal("restart changed enrollment")
	}

	// Simulate publishing to the key selected in the console.
	out := filepath.Join(t.TempDir(), "token")
	r := protocol.Release{Name: "app", Version: "1.0.0", Secret: true}
	if _, err := s.PublishFile(r, bytes.NewReader(encryptedSecret(t, identity, "sample")), nil); err != nil {
		t.Fatal(err)
	}
	changeDB(t, p, adminChange{Action: "plan", Name: "vps", Config: &agent.Config{
		Builds: []agent.BuildConfig{{Source: agent.Source{Name: "app"}, Out: out}},
	}})
	start()
	checkFile(t, out, "sample")

	other, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	post := func(token, value string, want int) {
		t.Helper()
		body, err := json.Marshal(protocol.KeyRegistration{PublicKey: value})
		if err != nil {
			t.Fatal(err)
		}
		w := adminRequest(h, "POST", "/v1/age-key", token, "", string(body))
		if w.Code != want || strings.Contains(w.Body.String(), value) {
			t.Fatalf("enrollment response %d, expected %d without key material", w.Code, want)
		}
	}
	post(protocol.RandomToken(), key, http.StatusUnauthorized)
	post(testToken, identity.String(), http.StatusBadRequest)
	post(testToken, "invalid", http.StatusBadRequest)
	post(testToken, key, http.StatusNoContent)
	post(testToken, other.Recipient().String(), http.StatusConflict)
	if publicKey() != key {
		t.Fatal("unexpected key replacement")
	}
	newToken := changeDB(t, p, adminChange{Action: "rotate", Name: "vps"}).Token
	if publicKey() != "" {
		t.Fatal("rotation retained the old enrollment")
	}
	post(testToken, key, http.StatusUnauthorized)
	post(newToken, other.Recipient().String(), http.StatusNoContent)
	changeDB(t, p, adminChange{Action: "delete", Name: "vps"})
	var count int
	if err := p.db.QueryRow("SELECT count(*) FROM agent_keys").Scan(&count); err != nil || count != 0 {
		t.Fatalf("client deletion left registered keys: %d %v", count, err)
	}
}

func TestAgentPreservesAgeIdentity(t *testing.T) {
	id := testIdentity(t)
	path := os.Getenv("INFRARED_AGE_KEY_FILE")
	key, err := agent.PublicKey()
	if err != nil || key != id.Recipient().String() {
		t.Fatal("existing identity not reused", err)
	}
	if err := os.WriteFile(path, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.PublicKey(); !errors.Is(err, agent.ErrSecretKey) {
		t.Fatal("accepted a damaged key")
	}
	checkFile(t, path, "damaged")
}
