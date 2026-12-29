package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Plans describe desired versions. They don't tell us what's installed on a VPS.
type releaseInfo struct {
	release
	Latest    bool     `json:"latest"`
	Pinned    []string `json:"pinned,omitempty"`
	Following []string `json:"following,omitempty"`
}

func describeReleases(all []release, clients map[string]clientPermissions) []releaseInfo {
	type ref struct{ name, version string }
	watchers := make(map[ref][]string)
	for name, c := range clients {
		add := func(src Source) {
			key := ref{src.Name, src.Version}
			watchers[key] = append(watchers[key], name)
		}
		for _, b := range c.Config.Builds {
			add(b.Source)
		}
		for _, img := range c.Config.Images {
			add(img.Source)
		}
		if c.Config.SelfUpdate {
			for _, component := range c.Read {
				if strings.HasPrefix(component, "infrared-") {
					add(Source{Name: component})
				}
			}
		}
	}
	for key, names := range watchers {
		slices.Sort(names)
		watchers[key] = slices.Compact(names)
	}
	out := make([]releaseInfo, len(all))
	for i, r := range all {
		out[i] = releaseInfo{release: r, Pinned: watchers[ref{r.Name, r.Version}]}
		if i == 0 || all[i-1].Name != r.Name {
			out[i].Latest = true
			out[i].Following = watchers[ref{r.Name, ""}]
		}
	}
	return out
}

func (s store) releaseRoutes(mux *http.ServeMux, p accessPolicy) {
	mux.HandleFunc("GET /admin/api/releases", func(w http.ResponseWriter, r *http.Request) {
		all, err := s.list(clientGrant{fullCatalog: true})
		if err != nil {
			log.Print(err)
			http.Error(w, "Catalogo non disponibile.", http.StatusServiceUnavailable)
			return
		}
		snapshot, err := p.snapshot(r.Context(), "", nil)
		if err != nil {
			log.Print(err)
			http.Error(w, "Piani non disponibili.", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(describeReleases(all, snapshot.Clients))
	})

	// A release cannot be deleted while its installation is being queued.
	var deletes sync.Mutex
	const path = "/admin/api/releases/{name}/{version}"
	mux.HandleFunc("POST "+path+"/install", func(w http.ResponseWriter, r *http.Request) {
		var selection struct {
			Clients []string `json:"clients"`
			SHA256  string   `json:"sha256"`
		}
		if decodeJSON(http.MaxBytesReader(w, r.Body, 1<<20), &selection) != nil ||
			len(selection.Clients) == 0 || !validDigest.MatchString(selection.SHA256) {
			http.Error(w, "Seleziona almeno un client e indica lo SHA-256 della release.", http.StatusBadRequest)
			return
		}
		seen := make(map[string]bool)
		for _, name := range selection.Clients {
			if !validName.MatchString(name) || seen[name] {
				http.Error(w, "Nome client non valido o duplicato.", http.StatusBadRequest)
				return
			}
			seen[name] = true
		}
		deletes.Lock()
		defer deletes.Unlock()
		item, ok := s.adminRelease(w, r)
		if !ok {
			return
		}
		w.Header().Del("ETag")
		if item.SHA256 != selection.SHA256 {
			http.Error(w, "Release cambiata. Ricarica il catalogo.", http.StatusPreconditionFailed)
			return
		}
		info, err := os.Lstat(filepath.Join(s.path(item.Name, item.Version), "blob"))
		if err != nil || !info.Mode().IsRegular() || info.Size() != item.Size {
			http.Error(w, "File della versione non disponibile.", http.StatusConflict)
			return
		}
		p.submitUpdates(w, r, selection.Clients, item.Name, versionChoice{Version: &item.Version, image: item.Image != ""}, true)
	})
	mux.HandleFunc("PUT "+path, func(w http.ResponseWriter, r *http.Request) {
		name, version := r.PathValue("name"), r.PathValue("version")
		if !validName.MatchString(name) || !validVersion.MatchString(version) || r.ContentLength <= 0 {
			http.Error(w, "Indica una build non vuota con nome e versione X.Y.Z.", http.StatusBadRequest)
			return
		}
		if r.ContentLength > p.maxBytes {
			http.Error(w, "La build supera il limite del server.", http.StatusRequestEntityTooLarge)
			return
		}
		// Browser uploads are builds only. Hash the stream while writing it.
		s.saveUpload(w, r, "admin", p.maxBytes, release{Name: name, Version: version})
	})
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		item, ok := s.adminRelease(w, r)
		if !ok {
			return
		}
		f, err := os.Open(filepath.Join(s.path(item.Name, item.Version), "blob"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != item.Size {
			http.Error(w, "File non disponibile.", http.StatusConflict)
			return
		}
		filename := item.Name + "-" + item.Version
		if item.Image != "" {
			filename += ".tar"
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeContent(w, r, filename, info.ModTime(), f)
	})
	mux.HandleFunc("DELETE "+path, func(w http.ResponseWriter, r *http.Request) {
		deletes.Lock()
		defer deletes.Unlock()
		item, ok := s.adminRelease(w, r)
		if !ok {
			return
		}
		if r.Header.Get("If-Match") != w.Header().Get("ETag") {
			http.Error(w, "Release cambiata. Ricarica il catalogo.", http.StatusPreconditionFailed)
			return
		}
		if err := s.removeRelease(item); err != nil {
			log.Print(err)
			http.Error(w, "Eliminazione non riuscita. Verifica la directory della release.", http.StatusConflict)
			return
		}
		log.Printf("admin: eliminata %s@%s", item.Name, item.Version)
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s store) adminRelease(w http.ResponseWriter, req *http.Request) (release, bool) {
	name, version := req.PathValue("name"), req.PathValue("version")
	if !validName.MatchString(name) || !validVersion.MatchString(version) {
		http.NotFound(w, req)
		return release{}, false
	}
	dir := s.path(name, version)
	for _, path := range []string{filepath.Dir(dir), dir, filepath.Join(dir, "release.json"), filepath.Join(dir, "blob")} {
		fi, err := os.Lstat(path)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 {
			http.NotFound(w, req)
			return release{}, false
		}
	}
	r, err := s.metadata(name, version)
	if err != nil {
		http.NotFound(w, req)
		return release{}, false
	}
	w.Header().Set("ETag", `"`+r.SHA256+`"`)
	return r, true
}

// Retire the version with one rename. Delete only the two known files, never
// recursively remove the component directory or follow a publisher's symlink.
func (s store) removeRelease(r release) error {
	dir := s.path(r.Name, r.Version)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != 2 || entries[0].Name() != "blob" || entries[1].Name() != "release.json" || !entries[0].Type().IsRegular() || !entries[1].Type().IsRegular() {
		return fmt.Errorf("contenuto inatteso in %s", dir)
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".delete-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	hidden := filepath.Join(tmp, "release")
	if err := os.Rename(dir, hidden); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(hidden, "blob")); err != nil {
		return errors.Join(err, os.Rename(hidden, dir))
	}
	if err := os.Remove(filepath.Join(hidden, "release.json")); err != nil {
		return err
	}
	return os.Remove(hidden)
}
