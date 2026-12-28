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

func writeYAML(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "client.yaml")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAgentConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	path := writeYAML(t, `
server: https://deploy.example.org
interval: 10m
builds:
  - name: app
    interval: 30s
    out: bin/app
    exec: true
    systemd: api
  - name: assets
    out: /srv/app/assets.zip
    version: 1.2.3
images:
  - name: web
    compose:
      file: stack/compose.yaml
      service: frontend
  - name: worker
self_update: true
`)
	p, err := readConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.jobs) != 5 || p.server != "https://deploy.example.org" {
		t.Fatal(p)
	}
	app, assets, web, worker, self := p.jobs[0], p.jobs[1], p.jobs[2], p.jobs[3], p.jobs[4]
	if app.interval != 30*time.Second || app.unit != "api.service" || app.out != filepath.Join(filepath.Dir(path), "bin/app") || app.mode != 0755 || app.pending == "" {
		t.Fatal(app)
	}
	if assets.interval != 10*time.Minute || assets.version != "1.2.3" || assets.pending != "" || assets.mode != 0644 {
		t.Fatal(assets)
	}
	if web.composeFile != filepath.Join(filepath.Dir(path), "stack/compose.yaml") || web.service != "frontend" || web.pending == "" {
		t.Fatal(web)
	}
	if worker.command != "load" || worker.pending != "" || self.command != "self-update" || self.interval != 10*time.Minute {
		t.Fatal(worker, self)
	}
}

func TestAgentInvalidConfig(t *testing.T) {
	for _, data := range []string{
		"{}",
		"builds: [{name: app}]",
		"builds: [{name: app, out: a, systemmd: api}]",
		"builds: [{name: app, out: a, out: b}]",
		"builds: [{name: app, out: a, version: 1.2}]",
		"builds: [{name: app, out: a}, {name: other, out: ./a}]",
		"images: [{name: x, compose: {service: api}}]",
		"images: [{name: x, interval: 0s}]",
		"images: [{name: x}, {name: x}]",
		"interval: -1s\nimages: [{name: x}]",
		"images: [{name: x}]\n---\nimages: [{name: y}]",
	} {
		if _, err := readConfig(writeYAML(t, data)); err == nil {
			t.Errorf("accepted %q", data)
		}
	}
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
	handler := s.handler("secret")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/releases" {
			lists.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	t.Setenv("INFRARED_URL", "http://127.0.0.1:1")
	path := writeYAML(t, "server: "+server.URL+`
builds:
  - {name: absent, out: absent}
  - {name: app, version: 1.0.0, out: bin/app}
images:
  - name: worker
`)
	err = run(t.Context(), []string{"agent", "-config", path, "-once"})
	if err == nil || !strings.Contains(err.Error(), "absent") {
		t.Fatal(err)
	}
	checkFile(t, filepath.Join(filepath.Dir(path), "bin/app"), "pinned")
	checkFile(t, os.Getenv("CALLS"), "load\n")
	if lists.Load() != 1 {
		t.Fatal("unexpected catalog requests", lists.Load())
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
	handler := s.handler("secret")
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
	t.Setenv("INFRARED_TOKEN", "secret")
	t.Setenv("INFRARED_URL", server.URL)
	path := writeYAML(t, `
interval: 1h
builds:
  - {name: slow, out: slow, interval: 20ms}
  - {name: app, out: app, interval: 20ms}
`)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"agent", "-config", path}) }()
	for _, expected := range []string{"first", "second"} {
		if expected == "second" {
			publishFile(t, s, "2.0.0", expected)
		}
		for {
			data, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "app"))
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
