package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

func loopback(host string) bool {
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

func (s store) routes(policy accessPolicy) (http.Handler, error) {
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
	repo := repository{store: s, remote: policy.s3}
	mux := http.NewServeMux()
	if policy.adminHash != "" {
		mux.Handle("/admin/", repo.adminHandler(policy))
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
		if !g.allows(r.PathValue("name")) {
			http.Error(w, "push non autorizzato", http.StatusForbidden)
			return
		}
		repo.receive(w, r, name, policy.maxBytes)
	}))
	return mux, nil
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
		g := clientGrant{Components: client.Read, config: client.Config}
		if r.Method == http.MethodPut {
			g.Components = client.Write
		}
		next(w, r, name, g)
	}
}

func (s repository) catalog(w http.ResponseWriter, req *http.Request, _ string, g clientGrant) {
	releases, err := s.catalogFor(req.Context(), g)
	if err != nil {
		log.Print(err)
		http.Error(w, "catalogo non disponibile", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(releases)
}

func (s repository) download(w http.ResponseWriter, req *http.Request, _ string, g clientGrant) {
	name, version := req.PathValue("name"), req.PathValue("version")
	if !g.allows(name) || !validName.MatchString(name) || !validVersion.MatchString(version) {
		http.NotFound(w, req)
		return
	}
	item, err := s.lookupRelease(req.Context(), name, version)
	if err != nil {
		if storageFailure(w, err) {
			return
		}
		http.NotFound(w, req)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	s.serveBlob(w, req, item)
}

func (s store) serve(ctx context.Context, addr, cert, key string, policy accessPolicy) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if (cert == "") != (key == "") {
		return errors.New("specifica sia -cert sia -key")
	}
	if cert == "" && !loopback(host) {
		return errors.New("per ascoltare fuori da localhost servono -cert e -key")
	}
	handler, err := s.routes(policy)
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

type client struct {
	base, token      string
	http             *http.Client
	installedSecrets sync.Map // component name -> secretFingerprint, process-local only
}

func newClient(base, token string, timeout time.Duration) (*client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && loopback(u.Hostname()))) {
		return nil, errors.New("INFRARED_URL deve essere HTTPS o HTTP su localhost")
	}
	return &client{base: strings.TrimRight(base, "/"), token: token, http: &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (c *client) get(ctx context.Context, path string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", path, resp.Status)
	}
	return resp.Body, nil
}

func (c *client) list(ctx context.Context) ([]release, error) {
	body, err := c.get(ctx, "/v1/releases")
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var all []release
	if err := json.NewDecoder(body).Decode(&all); err != nil {
		return nil, err
	}
	for _, r := range all {
		if err := r.validate(); err != nil {
			return nil, err
		}
	}
	return all, nil
}

func resolve(all []release, name, version string) (release, error) {
	var best release
	for _, r := range all {
		if r.Name != name || (version != "" && version != r.Version) {
			continue
		}
		if best.Version == "" || compareVersions(r.Version, best.Version) > 0 {
			best = r
		}
	}
	if best.Version == "" {
		return best, fmt.Errorf("nessuna release compatibile per %s %s", name, version)
	}
	return best, nil
}
