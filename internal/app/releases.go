package app

import (
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/secrets"
	"infrared/internal/storage"
)

// Plans describe desired versions. They don't tell us what's installed on a VPS.
type releaseInfo struct {
	protocol.Release
	Latest    bool     `json:"latest"`
	Pinned    []string `json:"pinned,omitempty"`
	Following []string `json:"following,omitempty"`
}

func describeReleases(all []protocol.Release, clients map[string]clientPermissions) []releaseInfo {
	type ref struct{ name, version string }
	watchers := make(map[ref][]string)
	for name, c := range clients {
		add := func(src agent.Source) {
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
					add(agent.Source{Name: component})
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
		out[i] = releaseInfo{Release: r, Pinned: watchers[ref{r.Name, r.Version}]}
		if i == 0 || all[i-1].Name != r.Name {
			out[i].Latest = true
			out[i].Following = watchers[ref{r.Name, ""}]
		}
	}
	return out
}

func (s releaseHandler) releaseRoutes(mux *http.ServeMux, p accessPolicy) {
	mux.HandleFunc("GET /admin/api/releases", func(w http.ResponseWriter, r *http.Request) {
		all, err := s.CatalogFor(r.Context(), storage.Filter{FullCatalog: true})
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
		if protocol.DecodeJSON(http.MaxBytesReader(w, r.Body, 1<<20), &selection) != nil ||
			len(selection.Clients) == 0 || !protocol.ValidDigest.MatchString(selection.SHA256) {
			http.Error(w, "Seleziona almeno un client e indica lo SHA-256 della release.", http.StatusBadRequest)
			return
		}
		seen := make(map[string]bool)
		for _, name := range selection.Clients {
			if !protocol.ValidName.MatchString(name) || seen[name] {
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
		if item.PasswordProtected {
			http.Error(w, secrets.ErrManualSecret.Error(), http.StatusBadRequest)
			return
		}
		if item.SHA256 != selection.SHA256 {
			http.Error(w, "Release cambiata. Ricarica il catalogo.", http.StatusPreconditionFailed)
			return
		}
		if !s.Available(r.Context(), item) {
			http.Error(w, "File della versione non disponibile.", http.StatusConflict)
			return
		}
		p.submitUpdates(w, r, selection.Clients, item.Name, versionChoice{Version: &item.Version, image: item.Image != ""}, true)
	})
	mux.HandleFunc("PUT "+path, func(w http.ResponseWriter, r *http.Request) {
		name, version := r.PathValue("name"), r.PathValue("version")
		if !protocol.ValidName.MatchString(name) || !protocol.ValidVersion.MatchString(version) || r.ContentLength <= 0 {
			http.Error(w, "Indica una build non vuota con nome e versione X.Y.Z.", http.StatusBadRequest)
			return
		}
		if r.ContentLength > p.maxBytes {
			http.Error(w, "La build supera il limite del server.", http.StatusRequestEntityTooLarge)
			return
		}
		s.saveUpload(w, r, "admin", p.maxBytes, protocol.Release{Name: name, Version: version})
	})
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		item, ok := s.adminRelease(w, r)
		if !ok {
			return
		}
		filename := item.Name + "-" + item.Version
		if item.Image != "" {
			filename += ".tar"
		} else if item.Secret {
			filename += ".age"
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		w.Header().Set("Content-Type", "application/octet-stream")
		s.ServeBlob(w, r, item)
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
		if err := s.DeleteRelease(r.Context(), item); err != nil {
			log.Print(err)
			http.Error(w, "Eliminazione non riuscita. Verifica l’archivio della release.", http.StatusConflict)
			return
		}
		log.Printf("admin: eliminata %s@%s", item.Name, item.Version)
		w.WriteHeader(http.StatusNoContent)
	})
}

func (s releaseHandler) adminRelease(w http.ResponseWriter, req *http.Request) (protocol.Release, bool) {
	name, version := req.PathValue("name"), req.PathValue("version")
	if !protocol.ValidName.MatchString(name) || !protocol.ValidVersion.MatchString(version) {
		http.NotFound(w, req)
		return protocol.Release{}, false
	}
	r, err := s.LookupRelease(req.Context(), name, version)
	if err != nil {
		if !storage.HandleError(w, err) {
			http.NotFound(w, req)
		}
		return protocol.Release{}, false
	}
	w.Header().Set("ETag", `"`+r.SHA256+`"`)
	return r, true
}
