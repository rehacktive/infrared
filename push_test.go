package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func grant(token string) string {
	return fmt.Sprintf("builder:\n  token_sha256: %q\n  components: [app, web]\n", tokenHash(token))
}

func TestRemotePush(t *testing.T) {
	var output bytes.Buffer
	if err := generateToken(&output, "INFRARED_PUSH_TOKEN"); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	token := strings.TrimPrefix(lines[0], "INFRARED_PUSH_TOKEN=")
	if !validDigest.MatchString(token) || len(lines) != 2 || lines[1] != "token_sha256: "+tokenHash(token) {
		t.Fatal("invalid push credentials")
	}
	s := store(t.TempDir())
	policy := accessPolicy{publishers: writeYAML(t, grant(token)), maxBytes: 1024}
	h, err := s.routes("reader", policy)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	t.Setenv("INFRARED_TOKEN", "")
	t.Setenv("INFRARED_PUSH_TOKEN", token)
	input := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(input, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"push", "-file", input, "app@1.2.3"}
	if err := run(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("expected conflict: %v", err)
	}
	t.Setenv("INFRARED_TOKEN", "reader")
	outputPath := filepath.Join(t.TempDir(), "app")
	if err := run(t.Context(), []string{"install", "-out", outputPath, "app"}); err != nil {
		t.Fatal(err)
	}
	checkFile(t, outputPath, "first")
	t.Setenv("INFRARED_PUSH_TOKEN", "")
	if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "INFRARED_PUSH_TOKEN") {
		t.Fatal("missing push token")
	}
}

func TestPushPermissions(t *testing.T) {
	token := strings.Repeat("a", 64)
	reader := strings.Repeat("b", 64)
	s := store(t.TempDir())
	path := writeYAML(t, grant(token))
	policy := accessPolicy{publishers: path, maxBytes: 8}
	h, err := s.routes(reader, policy)
	if err != nil {
		t.Fatal(err)
	}
	put := func(handler http.Handler, secret, name, body string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/v1/files/"+name+"/1.0.0", strings.NewReader(body))
		if secret != "" {
			req.Header.Set("Authorization", "Bearer "+secret)
		}
		req.Header.Set("X-Infrared-SHA256", fmt.Sprintf("%x", sha256.Sum256([]byte("build"))))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: got %d, want %d", name, rec.Code, want)
		}
	}
	disabled, err := s.routes(reader, accessPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	put(disabled, reader, "app", "build", http.StatusMethodNotAllowed)
	put(h, "", "app", "build", http.StatusUnauthorized)
	put(h, reader, "app", "build", http.StatusUnauthorized)
	put(h, strings.Repeat("c", 64), "app", "build", http.StatusUnauthorized)
	put(h, token, "infrared-linux-amd64", "build", http.StatusForbidden)
	put(h, token, "app", "wrong", http.StatusBadRequest)
	put(h, token, "app", "oversized", http.StatusRequestEntityTooLarge)
	if all, err := s.list(clientGrant{fullCatalog: true}); err != nil || len(all) != 0 {
		t.Fatal("unexpected publication", all, err)
	}
	put(h, token, "app", "build", http.StatusCreated)
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	put(h, token, "web", "build", http.StatusUnauthorized)
	for _, invalid := range []string{
		grant(reader),
		grant(token) + "other: {token_sha256: " + tokenHash(token) + ", components: [app]}",
		grant(token) + "  unexpected: true",
		grant(token) + "---\n{}",
		"bad: {}",
	} {
		if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.routes(reader, policy); err == nil {
			t.Fatal("invalid policy accepted at startup")
		}
		put(h, token, "web", "build", http.StatusServiceUnavailable)
	}
	for _, tc := range []struct {
		secret string
		want   int
	}{{reader, 200}, {token, 401}} {
		req := httptest.NewRequest(http.MethodGet, "/v1/releases", nil)
		req.Header.Set("Authorization", "Bearer "+tc.secret)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatal(rec.Code)
		}
	}
}

func TestPushImageTLS(t *testing.T) {
	token := strings.Repeat("e", 64)
	dest := store(t.TempDir())
	h, err := dest.routes("reader", accessPolicy{publishers: writeYAML(t, grant(token)), maxBytes: 4096})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(h)
	defer server.Close()
	c, err := newClient(server.URL, token, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	c.http.Transport = server.Client().Transport
	source := store(t.TempDir())
	r := release{Name: "web", Version: "1.2.3", Image: "web:1.2.3", ImageID: "sha256:" + strings.Repeat("f", 64)}
	r, err = source.publish(r, func(w io.Writer) error {
		_, err := io.WriteString(w, "archive")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- c.push(t.Context(), source, r) }()
	}
	first, second := <-results, <-results
	if first == nil {
		first, second = second, first
	}
	if second != nil || first == nil || !strings.Contains(first.Error(), "409") {
		t.Fatal(first, second)
	}
	all, err := dest.list(clientGrant{fullCatalog: true})
	if err != nil || len(all) != 1 || all[0] != r {
		t.Fatal(all, err)
	}
	checkFile(t, filepath.Join(dest.path(r.Name, r.Version), "blob"), "archive")
}
