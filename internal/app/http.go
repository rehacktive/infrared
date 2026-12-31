package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"infrared/internal/protocol"
	"infrared/internal/storage"
)

type releaseHandler struct{ storage.Repository }

func routes(s storage.Disk, policy accessPolicy) (http.Handler, error) {
	if policy.maxBytes <= 0 {
		return nil, errors.New("-max-push-bytes deve essere positivo")
	}
	if policy.db == nil {
		return nil, errors.New("database SQLite mancante")
	}
	if policy.adminHash != "" {
		var conflict bool
		if err := policy.db.QueryRow("SELECT EXISTS(SELECT 1 FROM clients WHERE token_sha256=?)", policy.adminHash).Scan(&conflict); err != nil {
			return nil, err
		}
		if conflict {
			return nil, errors.New("usa un token amministrativo diverso dai token dei client")
		}
	}
	policy.signals = newUpdateSignals()
	return storage.NewManager(policy.lifetime, s, policy.db, policy.s3, func(repo storage.Repository, manager *storage.Manager) *http.ServeMux {
		return releaseHandler{repo}.mux(policy, manager)
	})
}

func (repo releaseHandler) mux(policy accessPolicy, manager *storage.Manager) *http.ServeMux {
	mux := http.NewServeMux()
	if policy.adminHash != "" {
		mux.Handle("/admin/", repo.adminHandler(policy, manager))
	}
	mux.HandleFunc("GET /v1/config", policy.authorize(func(w http.ResponseWriter, r *http.Request, _ string, g clientGrant) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(g.config)
	}))
	mux.HandleFunc("POST /v1/age-key", policy.authorize(policy.registerAgentKey))
	mux.HandleFunc("GET /v1/releases", policy.authorize(repo.catalog))
	mux.HandleFunc("POST /v1/status", policy.authorize(policy.acceptReport))
	mux.HandleFunc("POST /v1/updates/next", policy.authorize(policy.nextUpdate))
	mux.HandleFunc("GET /v1/files/{name}/{version}", policy.authorize(repo.download))
	mux.HandleFunc("PUT /v1/files/{name}/{version}", policy.authorize(func(w http.ResponseWriter, r *http.Request, name string, g clientGrant) {
		if !g.Allows(r.PathValue("name")) {
			http.Error(w, "push non autorizzato", http.StatusForbidden)
			return
		}
		repo.receive(w, r, name, policy.maxBytes)
	}))
	return mux
}

func (p accessPolicy) authorize(next func(http.ResponseWriter, *http.Request, string, clientGrant)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		name, client, err := p.lookup(r.Context(), bearerHash(r))
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "accesso negato", http.StatusUnauthorized)
			return
		}
		if err != nil {
			log.Print(err)
			http.Error(w, "permessi non disponibili", http.StatusServiceUnavailable)
			return
		}
		if err := p.touch(r, name); err != nil && r.Context().Err() == nil {
			log.Printf("ultimo contatto %s: %v", name, err)
		}
		g := clientGrant{Filter: storage.Filter{Components: client.Read}, config: client.Config}
		if r.Method == http.MethodPut {
			g.Components = client.Write
		}
		next(w, r, name, g)
	}
}

func (s releaseHandler) catalog(w http.ResponseWriter, req *http.Request, _ string, g clientGrant) {
	releases, err := s.CatalogFor(req.Context(), g.Filter)
	if err != nil {
		log.Print(err)
		http.Error(w, "catalogo non disponibile", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(releases)
}

func (s releaseHandler) download(w http.ResponseWriter, req *http.Request, _ string, g clientGrant) {
	name, version := req.PathValue("name"), req.PathValue("version")
	if !g.Allows(name) || !protocol.ValidName.MatchString(name) || !protocol.ValidVersion.MatchString(version) {
		http.NotFound(w, req)
		return
	}
	item, err := s.LookupRelease(req.Context(), name, version)
	if err != nil {
		if storage.HandleError(w, err) {
			return
		}
		http.NotFound(w, req)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	s.ServeBlob(w, req, item)
}

func serve(ctx context.Context, s storage.Disk, addr, cert, key string, policy accessPolicy) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if (cert == "") != (key == "") {
		return errors.New("specifica sia -cert sia -key")
	}
	if cert == "" && !protocol.Loopback(host) {
		return errors.New("per ascoltare fuori da localhost servono -cert e -key")
	}
	handler, err := routes(s, policy)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(string(s), 0750); err != nil {
		return err
	}
	server := &http.Server{
		Addr: addr, Handler: handler,
		ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second,
	}
	go func() {
		<-ctx.Done()
		server.Close()
	}()
	log.Printf("server in ascolto su %s", addr)
	if cert != "" {
		err = server.ListenAndServeTLS(cert, key)
	} else {
		err = server.ListenAndServe()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
