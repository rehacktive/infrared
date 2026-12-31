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
	"sync/atomic"
	"testing"
	"time"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/storage"
)

func agentHandler(t *testing.T, s storage.Disk, cfg agent.Config) (accessPolicy, http.Handler) {
	t.Helper()
	if os.Getenv("INFRARED_AGE_KEY_FILE") == "" {
		t.Setenv("INFRARED_AGE_KEY_FILE", filepath.Join(t.TempDir(), "age.key"))
	}
	p := testPolicy(t, map[string]clientPermissions{"vps": {TokenHash: protocol.TokenHash(testToken), Read: []string{"app", "slow", "worker", "absent"}, Config: cfg}})
	h, err := routes(s, p)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("INFRARED_TOKEN", testToken)
	return p, h
}

func TestAgentOnce(t *testing.T) {
	s := activationCLI(t, "docker", `
case "$1 $2" in
  "image ls") if [ -f "$CALLS.loaded" ]; then echo "$IMAGE_ID"; fi ;;
  "image load") echo load >> "$CALLS"; echo loaded > "$CALLS.loaded" ;;
  *) exit 2 ;;
esac
`)
	id := "sha256:" + strings.Repeat("c", 64)
	t.Setenv("IMAGE_ID", id)
	publishFile(t, s, "1.0.0", "pinned")
	publishFile(t, s, "2.0.0", "new")
	_, err := s.Publish(protocol.Release{Name: "worker", Version: "1.0.0", Image: "worker:1", ImageID: id}, func(w io.Writer) error {
		_, err := io.WriteString(w, "archive")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var lists atomic.Int32
	dir := t.TempDir()
	policy, handler := agentHandler(t, s, agent.Config{
		Builds: []agent.BuildConfig{
			{Source: agent.Source{Name: "absent"}, Out: filepath.Join(dir, "absent")},
			{Source: agent.Source{Name: "app", Version: "1.0.0"}, Out: filepath.Join(dir, "app")}},
		Images: []agent.ImageConfig{{Source: agent.Source{Name: "worker"}}},
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/releases" {
			lists.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	err = Run(t.Context(), []string{"agent", "-once"})
	if err == nil || !strings.Contains(err.Error(), "absent") {
		t.Fatal(err)
	}
	checkFile(t, filepath.Join(dir, "app"), "pinned")
	checkFile(t, os.Getenv("CALLS"), "load\n")
	if lists.Load() != 1 {
		t.Fatal("unexpected catalog requests", lists.Load())
	}
	states, err := policy.activities(t.Context(), time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	updates := make(map[string]updateStatus)
	for _, update := range states["vps"].Updates {
		updates[update.Name] = update
	}
	if updates["app"].Installed != "1.0.0" || updates["worker"].Installed != "1.0.0" ||
		updates["worker"].Kind != "load" || updates["absent"].Stage != "resolve" || updates["absent"].Installed != "" {
		t.Fatal(updates)
	}
}

func TestAgentIndependentIntervals(t *testing.T) {
	s := storage.Disk(t.TempDir())
	publishFile(t, s, "1.0.0", "first")
	_, err := s.Publish(protocol.Release{Name: "slow", Version: "1.0.0"}, func(w io.Writer) error {
		_, err := io.WriteString(w, "slow")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	_, handler := agentHandler(t, s, agent.Config{Interval: "1h", Builds: []agent.BuildConfig{
		{Source: agent.Source{Name: "slow", Interval: "20ms"}, Out: filepath.Join(dir, "slow")},
		{Source: agent.Source{Name: "app", Interval: "20ms"}, Out: filepath.Join(dir, "app")},
	}})
	var slow atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/files/slow/") {
			slow.Add(1)
			<-r.Context().Done()
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, []string{"agent", "-poll", "10ms"}) }()
	for _, expected := range []string{"first", "second"} {
		if expected == "second" {
			publishFile(t, s, "2.0.0", expected)
		}
		for {
			data, _ := os.ReadFile(filepath.Join(dir, "app"))
			if string(data) == expected && slow.Load() > 0 {
				break
			}
			select {
			case err := <-done:
				t.Fatalf("agent stopped: %v", err)
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if slow.Load() != 1 {
		t.Fatal("overlapping downloads", slow.Load())
	}
}

func TestAgentReloadsPlan(t *testing.T) {
	s := storage.Disk(t.TempDir())
	publishFile(t, s, "1.0.0", "first")
	publishFile(t, s, "2.0.0", "second")
	p, h := agentHandler(t, s, agent.Config{})
	server := httptest.NewServer(h)
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := Run(ctx, []string{"agent", "-once"}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Run(ctx, []string{"agent", "-poll", "20ms"}) }()
	path := filepath.Join(t.TempDir(), "app")
	for _, step := range []struct{ version, content string }{{"1.0.0", "first"}, {"", "second"}} {
		config := agent.Config{Interval: "24h", Builds: []agent.BuildConfig{{Source: agent.Source{Name: "app", Version: step.version}, Out: path}}}
		changeDB(t, p, adminChange{Action: "plan", Name: "vps", Config: &config})
		for {
			if data, _ := os.ReadFile(path); string(data) == step.content {
				break
			}
			select {
			case err := <-done:
				t.Fatalf("agent stopped: %v", err)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
