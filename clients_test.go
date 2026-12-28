package main

import (
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnifiedPermissions(t *testing.T) {
	s := store(t.TempDir())
	publishFile(t, s, "1.0.0", "build")
	builder := strings.Repeat("a", 64)
	viewer := strings.Repeat("b", 64)
	writer := strings.Repeat("c", 64)
	shared := strings.Repeat("d", 64)
	yaml := fmt.Sprintf(`
builder:
  token_sha256: "%s"
  read: [app, web]
  write: [web, worker]
viewer:
  token_sha256: "%s"
  read: [app]
writer:
  token_sha256: "%s"
  write: [web]
`, tokenHash(builder), tokenHash(viewer), tokenHash(writer))
	path := writeYAML(t, yaml)
	h, err := s.routes(shared, accessPolicy{clients: path, maxBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	t.Setenv("INFRARED_TOKEN", builder)
	t.Setenv("INFRARED_PUSH_TOKEN", "")
	ctx := t.Context()
	input := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(input, []byte("next"), 0600); err != nil {
		t.Fatal(err)
	}
	push := func(name, wantError string) {
		t.Helper()
		err := run(ctx, []string{"push", "-file", input, name})
		if wantError == "" {
			if err != nil {
				t.Fatal(err)
			}
		} else if err == nil || !strings.Contains(err.Error(), wantError) {
			t.Fatalf("push %s: got %v, want %s", name, err, wantError)
		}
	}
	push("app@2.0.0", "403")
	push("web@1.0.0", "")
	push("worker@1.0.0", "")
	out := filepath.Join(t.TempDir(), "web")
	if err := run(ctx, []string{"install", "-out", out, "web"}); err != nil {
		t.Fatal(err)
	}
	checkFile(t, out, "next")

	c, err := configuredClient("")
	if err != nil {
		t.Fatal(err)
	}
	checkCatalog := func(token string, want string) {
		t.Helper()
		c.token = token
		all, err := c.list(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, r := range all {
			names = append(names, r.Name)
		}
		if got := strings.Join(names, ","); got != want {
			t.Fatalf("catalog: %q, want %q", got, want)
		}
	}
	checkCatalog(builder, "app,web")
	checkCatalog(viewer, "app")
	checkCatalog(writer, "")
	c.token = shared
	if _, err := c.list(ctx); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatal("shared token accepted", err)
	}
	c.token = writer
	if body, err := c.get(ctx, "/v1/files/web/1.0.0"); err == nil || !strings.Contains(err.Error(), "404") {
		if body != nil {
			body.Close()
		}
		t.Fatal("write permission granted download", err)
	}
	t.Setenv("INFRARED_TOKEN", viewer)
	push("web@2.0.0", "403")
	t.Setenv("INFRARED_PUSH_TOKEN", writer)
	push("web@2.0.0", "")
	checkCatalog(viewer, "app")
	t.Setenv("INFRARED_PUSH_TOKEN", "")

	update := func(contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	update(strings.Replace(yaml, "read: [app]", "read: [worker]\n  write: [app]", 1))
	checkCatalog(viewer, "worker")
	push("app@2.0.0", "")
	update("bad: [")
	push("app@3.0.0", "503")
	if _, err := c.list(ctx); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatal(err)
	}
	update("{}")
	push("app@3.0.0", "401")
	if _, err := c.list(ctx); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatal(err)
	}
}

func TestUnifiedImagePermissions(t *testing.T) {
	s := store(t.TempDir())
	source := store(t.TempDir())
	r := release{Name: "web", Version: "1.2.3", Image: "web:1.2.3", ImageID: "sha256:" + strings.Repeat("f", 64)}
	r, err := source.publish(r, func(w io.Writer) error {
		_, err := io.WriteString(w, "archive")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 64)
	path := writeYAML(t, fmt.Sprintf("ci: {token_sha256: %q, read: [web], write: [web]}", tokenHash(token)))
	h, err := s.routes("", accessPolicy{clients: path, maxBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	t.Setenv("INFRARED_TOKEN", token)
	c, err := configuredClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.push(t.Context(), source, r); err != nil {
		t.Fatal(err)
	}
	all, err := c.list(t.Context())
	if err != nil || len(all) != 1 || all[0] != r {
		t.Fatal(all, err)
	}
}

func TestUnifiedConfigErrors(t *testing.T) {
	s := store(t.TempDir())
	hash := tokenHash("example")
	entry := fmt.Sprintf("{token_sha256: %q, read: [app]}", hash)
	for _, data := range []string{
		"ci: " + entry + "\nvps: " + entry,
		"ci: " + entry + "\nci: " + entry,
		"ci: {token_sha256: invalid, read: [app]}",
		"ci: {token_sha256: " + hash + ", write: ['*']}",
		"ci: {token_sha256: " + hash + ", read: [../app]}",
		"ci: {token_sha256: " + hash + ", read: [], write: []}",
		"ci: {token_sha256: " + hash + ", read: [app], wirte: [app]}",
		"ci: " + entry + "\n---\n{}",
		grant("example"),
	} {
		if _, err := s.routes("shared", accessPolicy{clients: writeYAML(t, data), maxBytes: 1024}); err == nil {
			t.Fatal("invalid configuration accepted", data)
		}
	}
	clients := writeYAML(t, "ci: "+entry)
	for _, flag := range []string{"-readers", "-publishers"} {
		err := run(t.Context(), []string{"serve", "-clients", clients, flag, clients})
		if err == nil || !strings.Contains(err.Error(), "-clients") {
			t.Fatal(flag, err)
		}
	}
}
