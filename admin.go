package main

import (
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"go.yaml.in/yaml/v3"
)

//go:embed web/index.html web/admin.css web/admin.js
var adminAssets embed.FS

type adminChange struct {
	Action string   `json:"action"`
	Name   string   `json:"name"`
	Read   []string `json:"read"`
	Write  []string `json:"write"`
}

type adminSnapshot struct {
	Clients  map[string]clientPermissions `json:"clients"`
	Catalog  map[string]string            `json:"catalog,omitempty"`
	Revision string                       `json:"revision"`
	Token    string                       `json:"token,omitempty"`
}

func (s store) adminHandler(p accessPolicy) http.Handler {
	mux := http.NewServeMux()
	for path, file := range map[string]string{"/admin/{$}": "index.html", "/admin/admin.css": "admin.css", "/admin/admin.js": "admin.js"} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, adminAssets, "web/"+file)
		})
	}
	admin := grants{"admin": {TokenHash: p.adminHash}}
	var writes sync.Mutex
	api := func(w http.ResponseWriter, r *http.Request) {
		if name, _ := admin.authenticate(r); name == "" {
			http.Error(w, "Token amministratore non valido.", http.StatusUnauthorized)
			return
		}
		var change adminChange
		if r.Method == http.MethodPost {
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
			dec.DisallowUnknownFields()
			if dec.Decode(&change) != nil || dec.Decode(new(any)) != io.EOF {
				http.Error(w, "Richiesta non valida.", http.StatusBadRequest)
				return
			}
			// Compare and replace under the same lock, after reading the request body.
			writes.Lock()
			defer writes.Unlock()
		}
		clients, data, err := p.loadClients()
		if err != nil {
			log.Print(err)
			http.Error(w, "Verifica il file dei permessi sul server.", http.StatusServiceUnavailable)
			return
		}
		state := adminSnapshot{Clients: clients, Revision: revision(data)}
		if r.Method == http.MethodPost {
			if r.Header.Get("If-Match") != state.Revision {
				http.Error(w, "I permessi sono cambiati. Ricarica i client prima di salvare.", http.StatusPreconditionFailed)
				return
			}
			state.Token, err = change.apply(clients)
			if err == nil {
				err = p.validateClients(clients)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			data, err = saveClients(p.clients, clients)
			if err != nil {
				log.Print(err)
				http.Error(w, "Salvataggio non riuscito. Controlla i permessi della directory.", http.StatusInternalServerError)
				return
			}
			state.Revision = revision(data)
			log.Printf("admin: %s %s", change.Action, change.Name)
		} else {
			releases, err := s.list(clientGrant{fullCatalog: true})
			if err != nil {
				log.Print(err)
				http.Error(w, "Catalogo non disponibile.", http.StatusServiceUnavailable)
				return
			}
			state.Catalog = make(map[string]string)
			for _, release := range releases {
				if _, exists := state.Catalog[release.Name]; !exists {
					kind := "Build"
					if release.Image != "" {
						kind = "Docker"
					}
					state.Catalog[release.Name] = kind
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(state)
	}
	mux.HandleFunc("GET /admin/api/clients", api)
	mux.HandleFunc("POST /admin/api/clients", api)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
		mux.ServeHTTP(w, r)
	})
}

func revision(data []byte) string {
	return fmt.Sprintf(`"%x"`, sha256.Sum256(data))
}

func (c adminChange) apply(clients map[string]clientPermissions) (string, error) {
	current, exists := clients[c.Name]
	if !exists && c.Action != "create" {
		return "", errors.New("Client inesistente.")
	}
	var token string
	switch c.Action {
	case "create", "update":
		if c.Action == "create" {
			if exists {
				return "", errors.New("Esiste già un client con questo nome.")
			}
			token = randomToken()
			current.TokenHash = tokenHash(token)
		}
		current.Read, current.Write = c.Read, c.Write
	case "rotate":
		token = randomToken()
		current.TokenHash = tokenHash(token)
	case "delete":
		delete(clients, c.Name)
		return "", nil
	default:
		return "", errors.New("Operazione non valida.")
	}
	clients[c.Name] = current
	return token, nil
}

func saveClients(path string, clients map[string]clientPermissions) ([]byte, error) {
	data, err := yaml.Marshal(clients)
	if err != nil {
		return nil, err
	}
	// Follow a configured symlink without replacing the link itself.
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(target), ".infrared-clients-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return data, os.Rename(f.Name(), target)
}
