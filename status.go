package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"
)

// The agent supplies only the outcome. The authenticated request supplies the
// client identity, and the server supplies all timestamps.
type updateReport struct {
	RequestID string `json:"request_id,omitempty"`
	Changed   bool   `json:"changed,omitempty"`
	Name      string `json:"name,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Version   string `json:"version,omitempty"`
	Stage     string `json:"stage"`
	Error     string `json:"error,omitempty"`
}

type updateStatus struct {
	updateReport
	Checked   int64  `json:"checked"`
	Installed string `json:"installed,omitempty"`
	Confirmed int64  `json:"confirmed,omitempty"`
}

type clientActivity struct {
	AgePublicKey string         `json:"age_public_key,omitempty"`
	Manual       []manualUpdate `json:"manual,omitempty"`
	Seen         int64          `json:"seen"`
	Online       bool           `json:"online"`
	Updates      []updateStatus `json:"updates,omitempty"`
	Errors       []updateStatus `json:"errors,omitempty"`
}

func (p accessPolicy) touch(r *http.Request, name string) error {
	var poll int64
	if r.URL.Path == "/v1/config" {
		poll, _ = strconv.ParseInt(r.URL.Query().Get("poll_ms"), 10, 64)
		if poll < 1 || poll > int64(24*time.Hour/time.Millisecond) {
			poll = 30000
		}
	}
	_, err := p.db.ExecContext(r.Context(), `INSERT INTO activity(client,seen,poll_ms)
	SELECT name,?,? FROM clients WHERE name=? AND token_sha256=?
	ON CONFLICT(client) DO UPDATE SET seen=max(seen,excluded.seen),
	poll_ms=CASE WHEN excluded.poll_ms>0 THEN excluded.poll_ms ELSE poll_ms END`,
		time.Now().UnixMilli(), poll, name, bearerHash(r))
	return err
}

func (u updateReport) valid() bool {
	if u.RequestID != "" && (!validDigest.MatchString(u.RequestID) || u.Stage == "config" || u.Kind == "self-update") {
		return false
	}
	if len(u.Error) > 1024 || u.Version != "" && !validVersion.MatchString(u.Version) {
		return false
	}
	if u.Stage == "config" {
		return u.Name == "" && u.Kind == "" && u.Version == ""
	}
	if !validName.MatchString(u.Name) || (u.Kind != "install" && u.Kind != "load" && u.Kind != "self-update") {
		return false
	}
	switch u.Stage {
	case "ok":
		return u.Version != "" && u.Error == ""
	case "resolve", "catalog":
		return u.Error != ""
	case "install", "activate", "restart":
		return u.Version != "" && u.Error != ""
	}
	return false
}

func (p accessPolicy) acceptReport(w http.ResponseWriter, r *http.Request, name string, g clientGrant) {
	var report updateReport
	if decodeJSON(http.MaxBytesReader(w, r.Body, 8192), &report) != nil || !report.valid() {
		http.Error(w, "esito non valido", http.StatusBadRequest)
		return
	}
	if report.Name != "" && !g.allows(report.Name) {
		http.Error(w, "componente non autorizzato", http.StatusForbidden)
		return
	}
	if err := p.record(r.Context(), name, bearerHash(r), report); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "accesso negato", http.StatusUnauthorized)
			return
		}
		log.Print(err)
		http.Error(w, "stato non disponibile", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p accessPolicy) record(ctx context.Context, name, hash string, u updateReport) error {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	var installed string
	var confirmed int64
	// A failed activation happens after installing or verifying the artifact.
	// An earlier failure must leave the last confirmed version untouched.
	if u.Stage == "ok" || u.Stage == "activate" || u.Stage == "restart" {
		installed, confirmed = u.Version, now
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO updates(client,component,installed,confirmed,checked,report)
	SELECT name,?,?,?,?,? FROM clients WHERE name=? AND token_sha256=?
	ON CONFLICT(client,component) DO UPDATE SET
	installed=CASE WHEN excluded.confirmed>0 THEN excluded.installed ELSE installed END,
	confirmed=CASE WHEN excluded.confirmed>0 THEN excluded.confirmed ELSE confirmed END,
	checked=excluded.checked,report=excluded.report`, u.Name, installed, confirmed, now, string(data), name, hash)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	if u.RequestID != "" {
		outcome := "current"
		if u.Error != "" {
			outcome = "failed"
		} else if u.Changed {
			outcome = "updated"
		}
		if _, err = tx.ExecContext(ctx, `UPDATE manual_updates SET finished=?,outcome=?,version=?
			WHERE client=? AND component=? AND id=? AND started>0 AND finished=0`, now, outcome, u.Version, name, u.Name, u.RequestID); err != nil {
			return err
		}
	}
	if u.Error != "" {
		if _, err = tx.ExecContext(ctx, "INSERT INTO update_errors(client,checked,report) VALUES(?,?,?)", name, now, string(data)); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM update_errors WHERE client=? AND id IN (
			SELECT id FROM update_errors WHERE client=? ORDER BY id DESC LIMIT -1 OFFSET 20)`, name, name); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (p accessPolicy) clientStatus(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UnixMilli()
	clients, err := p.activities(r.Context(), now)
	if err != nil {
		log.Print(err)
		http.Error(w, "Stato non disponibile.", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"now": now, "clients": clients})
}

func (p accessPolicy) activities(ctx context.Context, now int64) (map[string]*clientActivity, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	out := make(map[string]*clientActivity)
	rows, err := tx.QueryContext(ctx, `SELECT name,coalesce(seen,0),coalesce(poll_ms,0),coalesce(public_key,'')
		FROM clients LEFT JOIN activity ON name=activity.client LEFT JOIN agent_keys ON name=agent_keys.client`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var poll int64
		var a clientActivity
		if err := rows.Scan(&name, &a.Seen, &poll, &a.AgePublicKey); err != nil {
			return nil, err
		}
		a.Online = a.Seen > 0 && now-a.Seen <= max(90000, 3*poll)
		out[name] = &a
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	events, err := tx.QueryContext(ctx, `SELECT client,installed,confirmed,checked,report,0 AS history FROM updates
		UNION ALL SELECT client,'',0,checked,report,id FROM update_errors ORDER BY history DESC, checked DESC`)
	if err != nil {
		return nil, err
	}
	defer events.Close()
	for events.Next() {
		var name string
		var data []byte
		var u updateStatus
		var history int64
		if err := events.Scan(&name, &u.Installed, &u.Confirmed, &u.Checked, &data, &history); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &u.updateReport); err != nil {
			return nil, err
		}
		a := out[name]
		if a == nil {
			continue
		}
		if history > 0 {
			a.Errors = append(a.Errors, u)
		} else if u.Name != "" || u.Error != "" {
			a.Updates = append(a.Updates, u)
		}
	}
	if err := events.Err(); err != nil {
		return nil, err
	}
	if err := readManualUpdates(ctx, tx, now, out); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}
