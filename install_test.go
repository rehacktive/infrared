package main

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestInstallReleaseOnSelectedClients(t *testing.T) {
	s := store(t.TempDir())
	build := publishFile(t, s, "1.0.0", "previous")
	latest := publishFile(t, s, "2.0.0", "current")
	image, err := s.publish(release{Name: "web", Version: "3.0.0", Image: "web:3", ImageID: "sha256:" + strings.Repeat("a", 64)}, func(w io.Writer) error {
		_, err := io.WriteString(w, "archive")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	clients := make(map[string]clientPermissions)
	for _, name := range []string{"a", "b", "c"} {
		clients[name] = clientPermissions{TokenHash: tokenHash(randomToken()), Read: []string{"app", "web"}, Config: agentConfig{
			Builds: []buildConfig{{Source: Source{Name: "app"}, Out: "/opt/" + name, Systemd: "backend"}},
			Images: []imageConfig{{Source: Source{Name: "web"}}},
		}}
	}
	clients["ci"] = clientPermissions{TokenHash: tokenHash(testToken), Write: []string{"app"}}
	clients["wrong"] = clientPermissions{TokenHash: tokenHash(randomToken()), Read: []string{"app"}, Config: agentConfig{Images: []imageConfig{{Source: Source{Name: "app"}}}}}
	p := testPolicy(t, clients)
	admin := randomToken()
	p.adminHash = tokenHash(admin)
	h, err := s.routes(p)
	if err != nil {
		t.Fatal(err)
	}
	rev := adminRequest(h, "GET", adminAPI, admin, "", "").Header().Get("ETag")
	install := func(r release, token, match string, code int, names ...string) *httptest.ResponseRecorder {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"clients": names, "sha256": r.SHA256})
		w := adminRequest(h, "POST", adminReleases+"/"+r.Name+"/"+r.Version+"/install", token, match, string(data))
		if w.Code != code {
			t.Fatalf("expected %d, got %d: %s", code, w.Code, w.Body)
		}
		return w
	}
	install(build, testToken, rev, 401, "a")
	install(build, admin, rev, 400)
	install(build, admin, rev, 400, "a", "a")
	install(build, admin, rev, 404, "a", "ci")
	install(build, admin, rev, 404, "a", "absent")
	install(build, admin, rev, 409, "a", "wrong")
	stale := build
	stale.SHA256 = latest.SHA256
	install(stale, admin, rev, 412, "a")
	status := func(name string) *clientActivity {
		t.Helper()
		all, err := p.activities(t.Context(), time.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		return all[name]
	}
	if len(status("a").Manual) != 0 {
		t.Fatal("partial enqueue")
	}
	w := install(build, admin, rev, 202, "a", "b")
	newRev := w.Header().Get("ETag")
	var result map[string]manualUpdate
	if newRev == rev || newRev == "" || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result) != 2 || result["a"].ID == result["b"].ID {
		t.Fatal(w.Header(), w.Body)
	}
	install(image, admin, rev, 412, "a", "b")
	install(latest, admin, newRev, 409, "c", "b")
	images := install(image, admin, newRev, 202, "a", "b")
	var imageResult map[string]manualUpdate
	if err := json.Unmarshal(images.Body.Bytes(), &imageResult); err != nil {
		t.Fatal(err)
	}
	snapshot, err := p.snapshot(t.Context(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b"} {
		client := snapshot.Clients[name]
		b := client.Config.Builds[0]
		if b.Version != "1.0.0" || b.Out != "/opt/"+name || b.Systemd != "backend" || client.Config.Images[0].Version != "3.0.0" || client.TokenHash != clients[name].TokenHash {
			t.Fatal(name, client.Config)
		}
		if len(status(name).Manual) != 2 {
			t.Fatal("missing requests", name)
		}
		want := map[string]string{"app": result[name].ID, "web": imageResult[name].ID}
		for range 2 {
			m, err := p.claim(t.Context(), name, client.TokenHash, client.Config.fingerprint())
			if err != nil || m.ID == "" || m.ID != want[m.Component] {
				t.Fatal(m, err)
			}
			delete(want, m.Component)
		}
	}
	c := snapshot.Clients["c"].Config
	if c.Builds[0].Version != "" || c.Images[0].Version != "" || len(status("c").Manual) != 0 {
		t.Fatal("changed unselected client")
	}
}
