package app

import (
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"infrared/internal/protocol"
	"infrared/internal/storage"
)

func activationCLI(t *testing.T, tool, script string) storage.Disk {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("PATH", dir)
	t.Setenv("CALLS", filepath.Join(dir, "calls"))
	if err := os.WriteFile(os.Getenv("CALLS"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INFRARED_PUSH_TOKEN", "private")
	header := `#!/bin/sh
set -eu
[ -z "${INFRARED_TOKEN+x}" ]
[ -z "${INFRARED_PUSH_TOKEN+x}" ]
`
	if err := os.WriteFile(filepath.Join(dir, tool), []byte(header+script), 0755); err != nil {
		t.Fatal(err)
	}
	s := storage.Disk(t.TempDir())
	server := httptest.NewServer(testHandler(t, s))
	t.Cleanup(server.Close)
	t.Setenv("INFRARED_TOKEN", testToken)
	t.Setenv("INFRARED_URL", server.URL)
	return s
}

func TestSystemdActivation(t *testing.T) {
	s := activationCLI(t, "systemctl", `
[ -f "$OUTPUT" ] || exit 2
echo "$*" >> "$CALLS"
[ "$FAIL" = "no" ]
`)
	out := filepath.Join(t.TempDir(), "app")
	t.Setenv("OUTPUT", out)
	t.Setenv("FAIL", "yes")
	publishFile(t, s, "1.0.0", "first")
	args := []string{"install", "-out", out, "-systemd", "api.service", "app"}
	if err := Run(t.Context(), args); err == nil {
		t.Fatal("restart failure ignored")
	}
	checkFile(t, out, "first")
	t.Setenv("FAIL", "no")
	for range 2 {
		if err := Run(t.Context(), args); err != nil {
			t.Fatal(err)
		}
	}
	restart := "--no-ask-password restart -- api.service\n"
	checkFile(t, os.Getenv("CALLS"), strings.Repeat(restart, 2))
	publishFile(t, s, "1.1.0", "second")
	if err := Run(t.Context(), []string{"install", "-out", out, "app"}); err != nil {
		t.Fatal(err)
	}
	checkFile(t, out, "second")
	if err := Run(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	checkFile(t, os.Getenv("CALLS"), strings.Repeat(restart, 2))
	args[len(args)-1] = "app@1.0.0"
	if err := Run(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	checkFile(t, out, "first")
	checkFile(t, os.Getenv("CALLS"), strings.Repeat(restart, 3))
}

func TestComposeActivation(t *testing.T) {
	s := activationCLI(t, "docker", `
case "$1 $2" in
"image ls") if [ -f "$STATE" ]; then echo "$ID"; fi ;;
"image load") echo load >> "$CALLS"; echo loaded > "$STATE" ;;
"compose -f")
  [ "$3" = "my stack.yaml" ]
  [ "$INFRARED_IMAGE" = "local/api:1.2.0" ]
  [ -f "$STATE" ]
  shift 3
  case "$1" in
    config) printf '{"services":{"api":{"image":"%s"}}}' "$CONFIG_IMAGE" ;;
    up) echo "$*" >> "$CALLS" ;;
    *) exit 2 ;;
  esac ;;
*) exit 2 ;;
esac
`)
	id := "sha256:" + strings.Repeat("a", 64)
	t.Setenv("ID", id)
	t.Setenv("STATE", filepath.Join(t.TempDir(), "loaded"))
	r := protocol.Release{Name: "backend", Version: "1.2.0", Image: "local/api:1.2.0", ImageID: id}
	if _, err := s.Publish(r, func(w io.Writer) error {
		_, err := io.WriteString(w, "archive")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	args := []string{"load", "-compose-file", "my stack.yaml", "-compose-service", "api", "backend"}
	t.Setenv("CONFIG_IMAGE", "local/api:old")
	if err := Run(t.Context(), args); err == nil {
		t.Fatal("wrong compose image accepted")
	}
	checkFile(t, os.Getenv("CALLS"), "load\n")
	t.Setenv("CONFIG_IMAGE", r.Image)
	for range 2 {
		if err := Run(t.Context(), args); err != nil {
			t.Fatal(err)
		}
	}
	checkFile(t, os.Getenv("CALLS"), "load\nup -d --no-deps --force-recreate --no-build --pull never api\n")
}

func TestInvalidActivation(t *testing.T) {
	t.Setenv("INFRARED_TOKEN", "")
	for _, args := range [][]string{
		{"load", "-compose-file", "compose.yaml", "app"},
		{"load", "-compose-service", "api", "app"},
		{"load", "-compose-file", "compose.yaml", "-compose-service", "--help", "app"},
		{"install", "-out", "app", "-systemd", "*.service", "app"},
		{"install", "-out", "app", "-systemd", "api.service other.service", "app"},
	} {
		if err := Run(t.Context(), args); err == nil || strings.Contains(err.Error(), "INFRARED_TOKEN") {
			t.Fatal(args, err)
		}
	}
}
