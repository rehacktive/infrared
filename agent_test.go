package main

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
)

func TestAgentConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	var cfg agentConfig
	err := importYAML(strings.NewReader(`
interval: 10m
builds:
  - name: app
    interval: 30s
    out: /bin/app
    exec: true
    systemd: api
  - name: assets
    out: /srv/app/assets.zip
    version: 1.2.3
images:
  - name: web
    compose:
      file: /stack/compose.yaml
      service: frontend
  - name: worker
self_update: true
`), &cfg)
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := cfg.jobs(true)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 5 {
		t.Fatal(jobs)
	}
	app, assets, web, worker, self := jobs[0], jobs[1], jobs[2], jobs[3], jobs[4]
	if app.interval != 30*time.Second || app.unit != "api.service" || app.out != "/bin/app" || app.mode != 0755 || app.pending == "" {
		t.Fatal(app)
	}
	if assets.interval != 10*time.Minute || assets.version != "1.2.3" || assets.pending != "" || assets.mode != 0644 {
		t.Fatal(assets)
	}
	if web.composeFile != "/stack/compose.yaml" || web.service != "frontend" || web.pending == "" {
		t.Fatal(web)
	}
	if worker.command != "load" || worker.pending != "" || self.command != "self-update" || self.interval != 10*time.Minute {
		t.Fatal(worker, self)
	}
}

func TestAgentInvalidConfig(t *testing.T) {
	for _, data := range []string{
		"builds: [{name: app}]",
		"builds: [{name: app, out: /a, systemmd: api}]",
		"builds: [{name: app, out: /a, out: /b}]",
		"builds: [{name: app, out: /a, version: 1.2}]",
		"builds: [{name: app, out: /a}, {name: other, out: /./a}]",
		"images: [{name: x, compose: {service: api}}]",
		"images: [{name: x, interval: 0s}]",
		"images: [{name: x}, {name: x}]",
		"interval: -1s\nimages: [{name: x}]",
		"images: [{name: x}]\n---\nimages: [{name: y}]",
	} {
		var cfg agentConfig
		if err := importYAML(strings.NewReader(data), &cfg); err == nil && cfg.validate([]string{"app", "other", "x", "y"}) == nil {
			t.Errorf("accepted %q", data)
		}
	}
}

func agentHandler(t *testing.T, s store, cfg agentConfig) (accessPolicy, http.Handler) {
	t.Helper()
	if os.Getenv("INFRARED_AGE_KEY_FILE") == "" {
		t.Setenv("INFRARED_AGE_KEY_FILE", filepath.Join(t.TempDir(), "age.key"))
	}
	p := testPolicy(t, map[string]clientPermissions{"vps": {TokenHash: tokenHash(testToken), Read: []string{"app", "slow", "worker", "absent"}, Config: cfg}})
	h, err := s.routes(p)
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
	_, err := s.publish(release{Name: "worker", Version: "1.0.0", Image: "worker:1", ImageID: id}, func(w io.Writer) error {
		_, err := io.WriteString(w, "archive")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var lists atomic.Int32
	dir := t.TempDir()
	policy, handler := agentHandler(t, s, agentConfig{
		Builds: []buildConfig{
			{Source: Source{Name: "absent"}, Out: filepath.Join(dir, "absent")},
			{Source: Source{Name: "app", Version: "1.0.0"}, Out: filepath.Join(dir, "app")}},
		Images: []imageConfig{{Source: Source{Name: "worker"}}},
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/releases" {
			lists.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	err = run(t.Context(), []string{"agent", "-once"})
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
	s := store(t.TempDir())
	publishFile(t, s, "1.0.0", "first")
	_, err := s.publish(release{Name: "slow", Version: "1.0.0"}, func(w io.Writer) error {
		_, err := io.WriteString(w, "slow")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	_, handler := agentHandler(t, s, agentConfig{Interval: "1h", Builds: []buildConfig{
		{Source: Source{Name: "slow", Interval: "20ms"}, Out: filepath.Join(dir, "slow")},
		{Source: Source{Name: "app", Interval: "20ms"}, Out: filepath.Join(dir, "app")},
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
	go func() { done <- run(ctx, []string{"agent", "-poll", "10ms"}) }()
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
	s := store(t.TempDir())
	publishFile(t, s, "1.0.0", "first")
	publishFile(t, s, "2.0.0", "second")
	p, h := agentHandler(t, s, agentConfig{})
	server := httptest.NewServer(h)
	defer server.Close()
	t.Setenv("INFRARED_URL", server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := run(ctx, []string{"agent", "-once"}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"agent", "-poll", "20ms"}) }()
	path := filepath.Join(t.TempDir(), "app")
	for _, step := range []struct{ version, content string }{{"1.0.0", "first"}, {"", "second"}} {
		config := agentConfig{Interval: "24h", Builds: []buildConfig{{Source: Source{Name: "app", Version: step.version}, Out: path}}}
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
