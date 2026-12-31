package app

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/storage"
	"infrared/web"
)

type adminChange struct {
	Config   *agent.Config `json:"config"`
	imported map[string]clientPermissions
	Action   string   `json:"action"`
	Name     string   `json:"name"`
	Read     []string `json:"read"`
	Write    []string `json:"write"`
}

type adminSnapshot struct {
	Clients  map[string]clientPermissions `json:"clients"`
	Catalog  map[string]string            `json:"catalog,omitempty"`
	Revision string                       `json:"revision"`
	Token    string                       `json:"token,omitempty"`
}

func (s releaseHandler) adminHandler(p accessPolicy, manager *storage.Manager) http.Handler {
	mux := http.NewServeMux()
	if p.web {
		web.Register(mux)
	}
	apiMux := http.NewServeMux()
	mux.HandleFunc("/admin/api/", func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(bearerHash(r)), []byte(p.adminHash)) != 1 {
			http.Error(w, "Token amministratore non valido.", http.StatusUnauthorized)
			return
		}
		apiMux.ServeHTTP(w, r)
	})
	manager.Register(apiMux)
	s.releaseRoutes(apiMux, p)
	apiMux.HandleFunc("GET /admin/api/status", p.clientStatus)
	apiMux.HandleFunc("POST /admin/api/clients/{name}/updates/{component}", p.queueUpdate(s))
	api := func(w http.ResponseWriter, r *http.Request) {
		var change *adminChange
		if r.Method == http.MethodPost {
			change = &adminChange{}
			body := http.MaxBytesReader(w, r.Body, 1<<20)
			var err error
			switch r.Pattern {
			case "POST /admin/api/import":
				change.Action = "import"
				err = protocol.ImportYAML(body, &change.imported)
			case "POST /admin/api/clients/{name}/import":
				var legacy struct {
					Server string       `yaml:"server"`
					Config agent.Config `yaml:",inline"`
				}
				err = protocol.ImportYAML(body, &legacy)
				change.Action = "plan"
				change.Name = r.PathValue("name")
				change.Config = &legacy.Config
				if err == nil && len(legacy.Config.Builds) == 0 && len(legacy.Config.Images) == 0 && !legacy.Config.SelfUpdate {
					err = errors.New("Il piano da importare è vuoto.")
				}
			default:
				err = protocol.DecodeJSON(body, change)
				if change.Action == "import" {
					err = errors.New("Usa /admin/api/import per importare i client.")
				}
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if change.Config != nil {
				err = s.checkPlanSecrets(r.Context(), *change.Config)
			}
			if err == nil {
				for _, client := range change.imported {
					if err = s.checkPlanSecrets(r.Context(), client.Config); err != nil {
						break
					}
				}
			}
			if err != nil {
				if storage.HandleError(w, err) {
					return
				}
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		state, err := p.snapshot(r.Context(), r.Header.Get("If-Match"), change)
		if err != nil {
			var bad invalidChange
			switch {
			case errors.Is(err, protocol.ErrStale):
				http.Error(w, err.Error(), http.StatusPreconditionFailed)
			case errors.As(err, &bad):
				http.Error(w, err.Error(), http.StatusBadRequest)
			default:
				log.Print(err)
				http.Error(w, "Database non disponibile.", http.StatusServiceUnavailable)
			}
			return
		}
		if change != nil {
			log.Printf("admin: %s %s", change.Action, change.Name)
		} else {
			releases, err := s.CatalogFor(r.Context(), storage.Filter{FullCatalog: true})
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
					} else if release.PasswordProtected {
						kind = "Password"
					} else if release.Secret {
						kind = "Secret"
					}
					state.Catalog[release.Name] = kind
				}
			}
		}
		w.Header().Set("ETag", state.Revision)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(state)
	}
	apiMux.HandleFunc("GET /admin/api/clients", api)
	apiMux.HandleFunc("POST /admin/api/clients", api)
	apiMux.HandleFunc("POST /admin/api/import", api)
	apiMux.HandleFunc("POST /admin/api/clients/{name}/import", api)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; object-src 'none'")
		mux.ServeHTTP(w, r)
	})
}

func (c adminChange) apply(clients map[string]clientPermissions) (string, error) {
	if c.Action == "import" {
		if len(clients) != 0 || len(c.imported) == 0 {
			return "", errors.New("Importa un elenco non vuoto in un database senza client.")
		}
		for name, client := range c.imported {
			clients[name] = client
		}
		return "", nil
	}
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
			token = protocol.RandomToken()
			current.TokenHash = protocol.TokenHash(token)
		}
		current.Read, current.Write = c.Read, c.Write
		if c.Config != nil {
			current.Config = *c.Config
		}
	case "plan":
		if c.Config == nil {
			return "", errors.New("Piano mancante.")
		}
		current.Config = *c.Config
	case "rotate":
		token = protocol.RandomToken()
		current.TokenHash = protocol.TokenHash(token)
	case "delete":
		delete(clients, c.Name)
		return "", nil
	default:
		return "", errors.New("Operazione non valida.")
	}
	clients[c.Name] = current
	return token, nil
}
