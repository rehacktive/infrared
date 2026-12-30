package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sync"
	"time"
)

const (
	queueTTL = 10 * time.Minute
	runTTL   = time.Hour
)

// The database owns the requests. Notifications only wake a client's open
// HTTP requests, so reconnects and server restarts cannot lose queued work.
type updateSignals struct {
	mu      sync.Mutex
	waiters map[string]map[chan struct{}]bool
}

func newUpdateSignals() *updateSignals {
	return &updateSignals{waiters: make(map[string]map[chan struct{}]bool)}
}

func (s *updateSignals) subscribe(name string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	if s.waiters[name] == nil {
		s.waiters[name] = make(map[chan struct{}]bool)
	}
	s.waiters[name][ch] = true
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.waiters[name], ch)
		if len(s.waiters[name]) == 0 {
			delete(s.waiters, name)
		}
	}
}

func (s *updateSignals) notify(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.waiters[name] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

type manualUpdate struct {
	ID        string `json:"id"`
	Component string `json:"component"`
	Requested int64  `json:"requested"`
	Started   int64  `json:"started,omitempty"`
	Finished  int64  `json:"finished,omitempty"`
	Outcome   string `json:"outcome"`
	Version   string `json:"version,omitempty"`
}

func (m manualUpdate) status(now int64) string {
	if m.Finished != 0 {
		return m.Outcome
	}
	if m.Started != 0 {
		if now-m.Started >= runTTL.Milliseconds() {
			return "expired"
		}
		return "running"
	}
	if now-m.Requested >= queueTTL.Milliseconds() {
		return "expired"
	}
	return "queued"
}

func readManualUpdates(ctx context.Context, tx *sql.Tx, now int64, clients map[string]*clientActivity) error {
	rows, err := tx.QueryContext(ctx, "SELECT client,id,component,requested,started,finished,outcome,version FROM manual_updates ORDER BY component")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var m manualUpdate
		if err := rows.Scan(&name, &m.ID, &m.Component, &m.Requested, &m.Started, &m.Finished, &m.Outcome, &m.Version); err != nil {
			return err
		}
		m.Outcome = m.status(now)
		if a := clients[name]; a != nil {
			a.Manual = append(a.Manual, m)
		}
	}
	return rows.Err()
}

// A component name is unique across builds and images in a validated plan.
func (cfg *agentConfig) source(component string) (*Source, bool) {
	for i := range cfg.Builds {
		if cfg.Builds[i].Name == component {
			return &cfg.Builds[i].Source, false
		}
	}
	for i := range cfg.Images {
		if cfg.Images[i].Name == component {
			return &cfg.Images[i].Source, true
		}
	}
	return nil, false
}

func (cfg agentConfig) fingerprint() string {
	data, _ := json.Marshal(cfg)
	return tokenHash(string(data))
}

type versionChoice struct {
	Version *string `json:"version"`
	image   bool
}

// An empty POST keeps the existing plan. An explicit empty version resumes
// following the latest release. Validate the release before changing SQLite.
func (p accessPolicy) queueUpdate(s repository) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name, component := r.PathValue("name"), r.PathValue("component")
		if !validName.MatchString(name) || !validName.MatchString(component) {
			http.Error(w, "Richiesta non valida.", http.StatusBadRequest)
			return
		}
		var choice versionChoice
		if err := s.checkAutomatic(r.Context(), component); err != nil {
			if storageFailure(w, err) {
				return
			}
			http.Error(w, errManualSecret.Error(), http.StatusBadRequest)
			return
		}
		if r.ContentLength != 0 {
			if decodeJSON(http.MaxBytesReader(w, r.Body, 1024), &choice) != nil || choice.Version == nil ||
				(*choice.Version != "" && !validVersion.MatchString(*choice.Version)) {
				http.Error(w, "Indica una versione X.Y.Z o una stringa vuota per seguire l’ultima.", http.StatusBadRequest)
				return
			}
			all, err := s.catalogFor(r.Context(), clientGrant{Components: []string{component}})
			if err != nil {
				http.Error(w, "Catalogo non disponibile.", http.StatusServiceUnavailable)
				return
			}
			item, err := resolve(all, component, *choice.Version)
			if err != nil {
				http.Error(w, "Versione non disponibile. Ricarica l’elenco.", http.StatusNotFound)
				return
			}
			if !s.available(r.Context(), item) {
				http.Error(w, "File della versione non disponibile.", http.StatusConflict)
				return
			}
			choice.image = item.Image != ""
		}
		p.submitUpdates(w, r, []string{name}, component, choice, false)
	}
}

// Both entry points share authorization, plan and queue checks. The original
// single-client endpoint returns a bare request for backwards compatibility.
func (p accessPolicy) submitUpdates(w http.ResponseWriter, r *http.Request, names []string, component string, choice versionChoice, batch bool) {
	updates, revision, err := p.enqueue(r.Context(), names, component, r.Header.Get("If-Match"), choice)
	if err != nil {
		switch {
		case errors.Is(err, errUpdateBusy), errors.Is(err, errWrongKind):
			http.Error(w, err.Error(), http.StatusConflict)
		case errors.Is(err, errStale):
			http.Error(w, err.Error(), http.StatusPreconditionFailed)
		case errors.Is(err, errNotTracked):
			http.Error(w, err.Error(), http.StatusNotFound)
		default:
			log.Print(err)
			http.Error(w, "Richiesta non disponibile.", http.StatusServiceUnavailable)
		}
		return
	}
	for name, m := range updates {
		p.signals.notify(name)
		log.Printf("admin: aggiornamento di %s per %s (%s)", component, name, m.Outcome)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", revision)
	w.WriteHeader(http.StatusAccepted)
	if batch {
		json.NewEncoder(w).Encode(updates)
	} else {
		json.NewEncoder(w).Encode(updates[names[0]])
	}
}

var (
	errNotTracked = errors.New("Client o componente non presente nel piano.")
	errUpdateBusy = errors.New("Un aggiornamento è già in corso per questo componente.")
	errWrongKind  = errors.New("Il tipo della release non corrisponde al componente del piano.")
)

// A single revision guards the entire selection. Commit all pins and queued
// requests before waking any agents, even if some were already pinned.
func (p accessPolicy) enqueue(ctx context.Context, names []string, component, match string, choice versionChoice) (map[string]manualUpdate, string, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	var rev string
	if err := tx.QueryRowContext(ctx, "SELECT revision FROM state WHERE id=1").Scan(&rev); err != nil {
		return nil, "", err
	}
	if match != `"`+rev+`"` {
		return nil, "", errStale
	}
	updates := make(map[string]manualUpdate, len(names))
	changed := false
	for _, name := range names {
		m, pinned, err := enqueueClient(ctx, tx, name, component, choice)
		if err != nil {
			return nil, "", fmt.Errorf("%s · %w", name, err)
		}
		updates[name] = m
		changed = changed || pinned
	}
	if changed {
		if err := tx.QueryRowContext(ctx, "UPDATE state SET revision=lower(hex(randomblob(16))) WHERE id=1 RETURNING revision").Scan(&rev); err != nil {
			return nil, "", err
		}
	}
	return updates, `"` + rev + `"`, tx.Commit()
}

// One outstanding request per client and component. Repeated clicks return
// the same request until the agent reports completion or its lease expires.
func enqueueClient(ctx context.Context, tx *sql.Tx, name, component string, choice versionChoice) (manualUpdate, bool, error) {
	m := manualUpdate{Component: component}
	var settings []byte
	var client clientPermissions
	err := tx.QueryRowContext(ctx, "SELECT settings,token_sha256 FROM clients WHERE name=?", name).Scan(&settings, &client.TokenHash)
	if errors.Is(err, sql.ErrNoRows) {
		return m, false, errNotTracked
	}
	if err != nil {
		return m, false, err
	}
	if err := json.Unmarshal(settings, &client); err != nil {
		return m, false, err
	}
	src, image := client.Config.source(component)
	if src == nil || !slices.Contains(client.Read, component) {
		return m, false, errNotTracked
	}
	if choice.Version != nil && image != choice.image {
		return m, false, errWrongKind
	}
	change := choice.Version != nil && *choice.Version != src.Version
	now := time.Now().UnixMilli()
	err = tx.QueryRowContext(ctx, "SELECT id,requested,started,finished FROM manual_updates WHERE client=? AND component=?", name, component).Scan(&m.ID, &m.Requested, &m.Started, &m.Finished)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return m, false, err
	}
	if err == nil && m.Finished == 0 && m.status(now) != "expired" {
		if change {
			return m, false, errUpdateBusy
		}
		m.Outcome = m.status(now)
		return m, false, nil
	}
	if change {
		src.Version = *choice.Version
		if err := putClient(ctx, tx, name, client); err != nil {
			return m, false, err
		}
	}
	m = manualUpdate{ID: randomToken(), Component: component, Requested: now, Outcome: "queued"}
	_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO manual_updates(client,component,id,requested) VALUES(?,?,?,?)", name, component, m.ID, now)
	return m, change, err
}

// Register before looking in SQLite to avoid a lost wake-up between a read
// and entering the wait. No database connection is held while waiting.
func (p accessPolicy) nextUpdate(w http.ResponseWriter, r *http.Request, name string, _ clientGrant) {
	plan := r.Header.Get("X-Infrared-Plan")
	if !validDigest.MatchString(plan) {
		http.Error(w, "piano mancante", http.StatusBadRequest)
		return
	}
	signal, unsubscribe := p.signals.subscribe(name)
	defer unsubscribe()
	timer := time.NewTimer(25 * time.Second)
	defer timer.Stop()
	for {
		m, err := p.claim(r.Context(), name, bearerHash(r), plan)
		switch {
		case err == nil:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(m)
			return
		case errors.Is(err, errStale):
			w.Header().Set("X-Infrared-Component", m.Component)
			http.Error(w, "ricarica il piano", http.StatusConflict)
			return
		case !errors.Is(err, sql.ErrNoRows):
			if r.Context().Err() == nil {
				log.Print(err)
			}
			http.Error(w, "richiesta non disponibile", http.StatusServiceUnavailable)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-timer.C:
			w.WriteHeader(http.StatusNoContent)
			return
		case <-signal:
		}
	}
}

func (p accessPolicy) claim(ctx context.Context, name, hash, plan string) (manualUpdate, error) {
	var m manualUpdate
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return m, err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	var settings []byte
	err = tx.QueryRowContext(ctx, `SELECT m.id,m.component,m.requested,c.settings
		FROM manual_updates m JOIN clients c ON c.name=m.client
		WHERE m.client=? AND c.token_sha256=? AND m.started=0 AND m.finished=0 AND m.requested>?
		ORDER BY m.requested LIMIT 1`, name, hash, now-queueTTL.Milliseconds()).Scan(&m.ID, &m.Component, &m.Requested, &settings)
	if err != nil {
		return m, err
	}
	var client clientPermissions
	if err := json.Unmarshal(settings, &client); err != nil {
		return m, err
	}
	if src, _ := client.Config.source(m.Component); src == nil || !slices.Contains(client.Read, m.Component) {
		return m, sql.ErrNoRows
	}
	if client.Config.fingerprint() != plan {
		return m, errStale
	}
	m.Started = now
	m.Outcome = "running"
	_, err = tx.ExecContext(ctx, "UPDATE manual_updates SET started=? WHERE id=?", now, m.ID)
	if err != nil {
		return m, err
	}
	return m, tx.Commit()
}
