package app

import (
	"context"
	"errors"
	"io"
	"net/http"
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

func testHandler(t *testing.T, s storage.Disk) http.Handler {
	t.Helper()
	h, err := routes(s, testPolicy(t, map[string]clientPermissions{"test": {TokenHash: protocol.TokenHash(testToken), Read: []string{"app", "backend", "worker", "slow", "absent"}}}))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func testClient(t *testing.T, s storage.Disk) *agent.Client {
	t.Helper()
	return clientWithToken(t, s, testToken)
}

func clientWithToken(t *testing.T, s storage.Disk, token string) *agent.Client {
	t.Helper()
	server := httptest.NewTLSServer(testHandler(t, s))
	t.Cleanup(server.Close)
	c, err := agent.NewClient(server.URL, token, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	c.HTTP.Transport = server.Client().Transport
	return c
}

func publishFile(t *testing.T, s storage.Disk, version, content string) protocol.Release {
	t.Helper()
	r, err := s.Publish(protocol.Release{Name: "app", Version: version}, func(w io.Writer) error {
		_, err := io.WriteString(w, content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func checkFile(t *testing.T, path, expected string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != expected {
		t.Fatalf("%s: %q, %v", path, data, err)
	}
}

func TestInstallAndRollback(t *testing.T) {
	s := storage.Disk(t.TempDir())
	t.Setenv("INFRARED_TOKEN", testToken)
	ctx := t.Context()
	targetPath := filepath.Join(t.TempDir(), "bin", "app")
	args := []string{"install", "-out", targetPath, "-exec", "app"}
	for _, v := range []string{"1.10.0", "1.2.0"} {
		file := filepath.Join(t.TempDir(), "input")
		if err := os.WriteFile(file, []byte(v), 0644); err != nil {
			t.Fatal(err)
		}
		if err := Run(ctx, []string{"publish", "-data", string(s), "-file", file, "app@" + v}); err != nil {
			t.Fatal(err)
		}
	}
	// The CLI uses the system trust store. Exercise it over loopback HTTP.
	server := httptest.NewServer(testHandler(t, s))
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	if err := Run(ctx, args); err != nil {
		t.Fatal(err)
	}
	checkFile(t, targetPath, "1.10.0")
	before, err := os.Stat(targetPath)
	if err != nil || before.Mode().Perm() != 0755 {
		t.Fatal("missing executable")
	}
	if err := Run(ctx, args); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(targetPath)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("unnecessary replacement")
	}
	args[len(args)-1] = "app@1.2.0"
	if err := Run(ctx, args); err != nil {
		t.Fatal(err)
	}
	checkFile(t, targetPath, "1.2.0")
}

func TestRejectCorruptDownload(t *testing.T) {
	s := storage.Disk(t.TempDir())
	c := testClient(t, s)
	r := publishFile(t, s, "1.0.0", "good")
	target := agent.Target{Command: "install", Out: filepath.Join(t.TempDir(), "app"), Mode: 0644}
	if err := os.WriteFile(target.Out, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"evil", "go", "good!"} {
		if err := os.WriteFile(filepath.Join(s.Path("app", "1.0.0"), "blob"), []byte(bad), 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Apply(t.Context(), target, r); err == nil {
			t.Fatal("accepted corrupt file")
		}
		checkFile(t, target.Out, "old")
	}
	files, err := os.ReadDir(filepath.Dir(target.Out))
	if err != nil || len(files) != 1 {
		t.Fatal("temporary file left behind")
	}
}

func TestStoreAndAuth(t *testing.T) {
	s := storage.Disk(t.TempDir())
	c := testClient(t, s)
	publishFile(t, s, "1.0.0", "first")
	for _, r := range []protocol.Release{
		{Name: "app", Version: "1.0.0"},
		{Name: "../other", Version: "2.0.0"},
		{Name: "app", Version: "../x"},
	} {
		if _, err := s.Publish(r, func(io.Writer) error { t.Fatal("invalid publish"); return nil }); err == nil {
			t.Fatal(r)
		}
	}
	_, err := s.Publish(protocol.Release{Name: "app", Version: "2.0.0"}, func(w io.Writer) error {
		return io.ErrUnexpectedEOF
	})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	all, err := c.List(t.Context())
	if err != nil || len(all) != 1 {
		t.Fatal(all, err)
	}
	c = clientWithToken(t, s, "wrong")
	for _, path := range []string{"/v1/releases", "/v1/files/app/1.0.0"} {
		if _, err := c.Get(t.Context(), path); err == nil || !strings.Contains(err.Error(), "401") {
			t.Fatal(err)
		}
	}
	if _, err := agent.NewClient("http://example.org", "x", time.Second); err == nil {
		t.Fatal("remote plaintext URL")
	}
	if err := serve(t.Context(), s, ":8080", "", "", accessPolicy{}); err == nil {
		t.Fatal("remote plaintext listener")
	}
}

func TestWatch(t *testing.T) {
	s := storage.Disk(t.TempDir())
	c := testClient(t, s)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	target := agent.Target{Command: "install", Name: "app", Out: filepath.Join(t.TempDir(), "out"), Mode: 0644}
	done := make(chan error, 1)
	go func() { done <- c.Sync(ctx, target, 20*time.Millisecond) }()
	for _, version := range []string{"1.0.0", "2.0.0"} {
		publishFile(t, s, version, version)
		deadline := time.Now().Add(5 * time.Second)
		for {
			data, _ := os.ReadFile(target.Out)
			if string(data) == version {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("watch timeout", version)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	cancel()
	if !errors.Is(<-done, context.Canceled) {
		t.Fatal("watch did not stop")
	}
}

func TestRejectInvalidSelfUpdate(t *testing.T) {
	s := storage.Disk(t.TempDir())
	c := testClient(t, s)
	r := publishFile(t, s, "1.0.0", "bogus")
	target := agent.Target{Command: "self-update", Out: filepath.Join(t.TempDir(), "infrared"), Mode: 0755}
	if err := os.WriteFile(target.Out, []byte("existing"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Apply(t.Context(), target, r); err == nil {
		t.Fatal("accepted invalid binary")
	}
	checkFile(t, target.Out, "existing")
}
