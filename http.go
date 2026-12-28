package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func loopback(host string) bool {
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

func (s store) handler(token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/releases", func(w http.ResponseWriter, req *http.Request) {
		releases, err := s.list()
		if err != nil {
			log.Print(err)
			http.Error(w, "catalogo non disponibile", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(releases)
	})
	mux.HandleFunc("GET /v1/files/{name}/{version}", func(w http.ResponseWriter, req *http.Request) {
		name, version := req.PathValue("name"), req.PathValue("version")
		if !validName.MatchString(name) || !validVersion.MatchString(version) {
			http.NotFound(w, req)
			return
		}
		dir := s.path(name, version)
		if _, err := os.Stat(filepath.Join(dir, "release.json")); err != nil {
			http.NotFound(w, req)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, req, filepath.Join(dir, "blob"))
	})
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if token == "" || subtle.ConstantTimeCompare([]byte(req.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "accesso negato", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, req)
	})
}

func (s store) serve(ctx context.Context, addr, cert, key, token string, policy pushPolicy) error {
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
	handler, err := s.routes(token, policy)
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
	base, token string
	http        *http.Client
}

func newClient(base, token string, timeout time.Duration) (*client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && loopback(u.Hostname()))) {
		return nil, errors.New("INFRARED_URL deve essere HTTPS o HTTP su localhost")
	}
	return &client{strings.TrimRight(base, "/"), token, &http.Client{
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
