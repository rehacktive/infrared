package web

import (
	"embed"
	"net/http"
)

//go:embed index.html admin.css i18n.js admin.js releases.js status.js install.js storage.js age-worker.js
var assets embed.FS

// Register exposes the embedded console under /admin/.
func Register(mux *http.ServeMux) {
	for path, file := range map[string]string{
		"/admin/{$}":           "index.html",
		"/admin/admin.css":     "admin.css",
		"/admin/admin.js":      "admin.js",
		"/admin/releases.js":   "releases.js",
		"/admin/status.js":     "status.js",
		"/admin/i18n.js":       "i18n.js",
		"/admin/storage.js":    "storage.js",
		"/admin/install.js":    "install.js",
		"/admin/age-worker.js": "age-worker.js",
	} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, assets, file)
		})
	}
}
