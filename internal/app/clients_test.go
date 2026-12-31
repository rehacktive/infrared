package app

import (
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/storage"
)

func TestUnifiedPermissions(t *testing.T) {
	s := storage.Disk(t.TempDir())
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
`, protocol.TokenHash(builder), protocol.TokenHash(viewer), protocol.TokenHash(writer))
	p := importClients(t, yaml)
	h, err := routes(s, p)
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
		err := Run(ctx, []string{"push", "-file", input, name})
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
	if err := Run(ctx, []string{"install", "-out", out, "web"}); err != nil {
		t.Fatal(err)
	}
	checkFile(t, out, "next")

	clientFor := func(token string) *agent.Client {
		t.Helper()
		c, err := agent.NewClient(server.URL, token, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	checkCatalog := func(token string, want string) {
		t.Helper()
		all, err := clientFor(token).List(ctx)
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
	if _, err := clientFor(shared).List(ctx); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatal("shared token accepted", err)
	}
	if body, err := clientFor(writer).Get(ctx, "/v1/files/web/1.0.0"); err == nil || !strings.Contains(err.Error(), "404") {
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

	changeDB(t, p, adminChange{Action: "update", Name: "viewer", Read: []string{"worker"}, Write: []string{"app"}})
	checkCatalog(viewer, "worker")
	push("app@2.0.0", "")
	reader := clientFor(viewer)
	changeDB(t, p, adminChange{Action: "delete", Name: "viewer"})
	push("app@3.0.0", "401")
	if _, err := reader.List(ctx); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatal(err)
	}
	p.db.Close()
	push("app@3.0.0", "503")
	if _, err := reader.List(ctx); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatal(err)
	}
}

func TestUnifiedImagePermissions(t *testing.T) {
	s := storage.Disk(t.TempDir())
	source := storage.Disk(t.TempDir())
	r := protocol.Release{Name: "web", Version: "1.2.3", Image: "web:1.2.3", ImageID: "sha256:" + strings.Repeat("f", 64)}
	r, err := source.Publish(r, func(w io.Writer) error {
		_, err := io.WriteString(w, "archive")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 64)
	p := importClients(t, fmt.Sprintf("ci: {token_sha256: %q, read: [web], write: [web]}", protocol.TokenHash(token)))
	h, err := routes(s, p)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	t.Setenv("INFRARED_TOKEN", token)
	c, err := agent.ConfiguredClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Push(t.Context(), source.Path(r.Name, r.Version), r); err != nil {
		t.Fatal(err)
	}
	all, err := c.List(t.Context())
	if err != nil || len(all) != 1 || all[0] != r {
		t.Fatal(all, err)
	}
}

func TestUnifiedConfigErrors(t *testing.T) {
	p := testPolicy(t, nil)
	hash := protocol.TokenHash("example")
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
		var clients map[string]clientPermissions
		if err := protocol.ImportYAML(strings.NewReader(data), &clients); err == nil && p.validateClients(clients) == nil {
			t.Fatal("invalid configuration accepted", data)
		}
	}
}
