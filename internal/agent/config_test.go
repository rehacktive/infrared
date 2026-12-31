package agent

import (
	"strings"
	"testing"
	"time"

	"infrared/internal/protocol"
)

func TestAgentConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	var cfg Config
	err := protocol.ImportYAML(strings.NewReader(`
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
	if app.interval != 30*time.Second || app.unit != "api.service" || app.Out != "/bin/app" || app.Mode != 0755 || app.pending == "" {
		t.Fatal(app)
	}
	if assets.interval != 10*time.Minute || assets.version != "1.2.3" || assets.pending != "" || assets.Mode != 0644 {
		t.Fatal(assets)
	}
	if web.composeFile != "/stack/compose.yaml" || web.service != "frontend" || web.pending == "" {
		t.Fatal(web)
	}
	if worker.Command != "load" || worker.pending != "" || self.Command != "self-update" || self.interval != 10*time.Minute {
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
		var cfg Config
		if err := protocol.ImportYAML(strings.NewReader(data), &cfg); err == nil && cfg.Validate([]string{"app", "other", "x", "y"}) == nil {
			t.Errorf("accepted %q", data)
		}
	}
}
