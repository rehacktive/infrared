package app

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/storage"
)

const adminReleases = "/admin/api/releases"

func TestAdminReleaseCatalog(t *testing.T) {
	s := storage.Disk(t.TempDir())
	first := publishFile(t, s, "1.2.0", "previous")
	latest := publishFile(t, s, "1.10.0", "current")
	image, err := s.Publish(protocol.Release{Name: "web", Version: "2.0.0", Image: "web:2", ImageID: "sha256:" + strings.Repeat("b", 64)}, func(w io.Writer) error {
		_, err := io.WriteString(w, "archive")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	clientToken := protocol.RandomToken()
	p := testPolicy(t, map[string]clientPermissions{
		"fixed": {TokenHash: protocol.TokenHash(testToken), Read: []string{"app"}, Write: []string{"app"}, Config: agent.Config{Builds: []agent.BuildConfig{{Source: agent.Source{Name: "app", Version: "1.2.0"}, Out: "/opt/app"}}}},
		"auto":  {TokenHash: protocol.TokenHash(clientToken), Read: []string{"app", "web"}, Config: agent.Config{Builds: []agent.BuildConfig{{Source: agent.Source{Name: "app"}, Out: "/opt/app"}}, Images: []agent.ImageConfig{{Source: agent.Source{Name: "web"}}}}},
	})
	secret := protocol.RandomToken()
	p.adminHash = protocol.TokenHash(secret)
	h, err := routes(s, p)
	if err != nil {
		t.Fatal(err)
	}
	versions := func() []releaseInfo {
		t.Helper()
		w := adminRequest(h, "GET", adminReleases, secret, "", "")
		var result []releaseInfo
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w.Code, w.Body)
		}
		return result
	}
	got := versions()
	if len(got) != 3 || got[0].Release != latest || !got[0].Latest || strings.Join(got[0].Following, ",") != "auto" ||
		got[1].Release != first || got[1].Latest || strings.Join(got[1].Pinned, ",") != "fixed" ||
		got[2].Release != image || strings.Join(got[2].Following, ",") != "auto" {
		t.Fatal(got)
	}
	path := adminReleases + "/app/1.10.0"
	tag := "\"" + latest.SHA256 + "\""
	for _, token := range []string{"", clientToken, testToken} {
		for _, method := range []string{"GET", "PUT", "DELETE"} {
			w := adminRequest(h, method, path, token, tag, "unauthorized")
			if w.Code != 401 {
				t.Fatal(method, w.Code)
			}
		}
		if w := adminRequest(h, "GET", adminReleases, token, "", ""); w.Code != 401 {
			t.Fatal("catalog visible")
		}
	}
	w := adminRequest(h, "GET", adminReleases+"/web/2.0.0", secret, "", "")
	if w.Code != 200 || w.Body.String() != "archive" || !strings.Contains(w.Header().Get("Content-Disposition"), "web-2.0.0.tar") {
		t.Fatal(w.Code, w.Header())
	}
	if w = adminRequest(h, "GET", path, secret, tag, ""); w.Code != 200 || w.Body.String() != "current" || w.Header().Get("ETag") != tag {
		t.Fatal(w.Code, w.Header())
	}
	for _, bad := range []string{"", "*", "\"wrong\""} {
		if w = adminRequest(h, "DELETE", path, secret, bad, ""); w.Code != 412 {
			t.Fatal(w.Code)
		}
	}
	if w = adminRequest(h, "DELETE", path, secret, tag, ""); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body)
	}
	if _, err := os.Stat(s.Path("app", "1.10.0")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if w = adminRequest(h, "DELETE", path, secret, tag, ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	got = versions()
	if len(got) != 2 || got[0].Release != first || !got[0].Latest || len(got[0].Following) != 1 || len(got[0].Pinned) != 1 || got[1].Release != image {
		t.Fatal(got)
	}
	checkFile(t, filepath.Join(s.Path("app", "1.2.0"), "blob"), "previous")
	if w = adminRequest(h, "GET", "/v1/files/app/1.10.0", testToken, "", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w = adminRequest(h, "GET", "/v1/files/app/1.2.0", testToken, "", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w = adminRequest(h, "GET", "/v1/config", testToken, "", ""); !strings.Contains(w.Body.String(), "1.2.0") {
		t.Fatal(w.Body)
	}
	if w = adminRequest(h, "DELETE", adminReleases+"/web/2.0.0", secret, "\""+image.SHA256+"\"", ""); w.Code != 204 || len(versions()) != 1 {
		t.Fatal(w.Code)
	}
}

func TestAdminUploadAndDeleteSafety(t *testing.T) {
	s := storage.Disk(t.TempDir())
	p := testPolicy(t, nil)
	p.maxBytes = 5
	token := protocol.RandomToken()
	p.adminHash = protocol.TokenHash(token)
	h, err := routes(s, p)
	if err != nil {
		t.Fatal(err)
	}
	path := adminReleases + "/app/1.0.0"
	for _, tc := range []struct {
		path, body string
		code       int
	}{
		{path, "", 400}, {path, "toolarge", 413}, {adminReleases + "/app/latest", "ok", 400}, {adminReleases + "/%2e%2e/1.0.0", "ok", 400},
		{path, "valid", 201}, {path, "other", 409},
	} {
		w := adminRequest(h, "PUT", tc.path, token, "", tc.body)
		if w.Code != tc.code {
			t.Fatal(w.Code, w.Body)
		}
	}
	item, err := s.Metadata("app", "1.0.0")
	if err != nil || item.SHA256 != protocol.TokenHash("valid") || item.Size != 5 || item.Image != "" {
		t.Fatal(item, err)
	}
	tag := "\"" + item.SHA256 + "\""
	dir := s.Path("app", "1.0.0")
	if err := os.WriteFile(filepath.Join(dir, "extra"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := adminRequest(h, "DELETE", path, token, tag, ""); w.Code != 409 {
		t.Fatal(w.Code)
	}
	checkFile(t, filepath.Join(dir, "blob"), "valid")
	checkFile(t, filepath.Join(dir, "extra"), "keep")
	for _, bad := range []string{"/%2e%2e/1.0.0", "/app/%2e%2e", "/app/1.0.0%2fother", "/app/latest"} {
		if w := adminRequest(h, "DELETE", adminReleases+bad, token, tag, ""); w.Code != 404 {
			t.Fatal(bad, w.Code)
		}
	}
	other := storage.Disk(t.TempDir())
	external := publishFile(t, other, "1.0.0", "outside")
	if err := os.Symlink(filepath.Dir(other.Path("app", "1.0.0")), filepath.Join(string(s), "link")); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "DELETE"} {
		if w := adminRequest(h, method, adminReleases+"/link/1.0.0", token, "\""+external.SHA256+"\"", ""); w.Code != 404 {
			t.Fatal(method, w.Code)
		}
	}
	checkFile(t, filepath.Join(other.Path("app", "1.0.0"), "blob"), "outside")
}
