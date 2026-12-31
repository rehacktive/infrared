package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"

	"infrared/internal/protocol"
)

// A client's permissions and deployment plan form one unit. Keeping them in
// one row makes the token lookup and the configuration read a single snapshot.
const schema = `
CREATE TABLE IF NOT EXISTS storage (
 id INTEGER PRIMARY KEY CHECK(id=1),
 revision TEXT NOT NULL,
 settings TEXT NOT NULL CHECK(json_valid(settings))
) STRICT;
INSERT OR IGNORE INTO storage VALUES(1, lower(hex(randomblob(16))), '{}');

CREATE TABLE IF NOT EXISTS clients (
	name TEXT PRIMARY KEY NOT NULL,
	token_sha256 TEXT UNIQUE NOT NULL CHECK(length(token_sha256) = 64),
	settings TEXT NOT NULL CHECK(json_valid(settings))
) STRICT;
CREATE TABLE IF NOT EXISTS agent_keys (
	client TEXT PRIMARY KEY REFERENCES clients(name) ON DELETE CASCADE,
	public_key TEXT NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS state (
	id INTEGER PRIMARY KEY CHECK(id=1),
	revision TEXT NOT NULL
) STRICT;
INSERT OR IGNORE INTO state VALUES(1, lower(hex(randomblob(16))));
CREATE TABLE IF NOT EXISTS activity (
	client TEXT PRIMARY KEY REFERENCES clients(name) ON DELETE CASCADE,
	seen INTEGER NOT NULL,
	poll_ms INTEGER NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS updates (
	client TEXT NOT NULL REFERENCES clients(name) ON DELETE CASCADE,
	component TEXT NOT NULL,
	installed TEXT NOT NULL,
	confirmed INTEGER NOT NULL,
	checked INTEGER NOT NULL,
	report TEXT NOT NULL CHECK(json_valid(report)),
	PRIMARY KEY (client, component)
) STRICT;
CREATE TABLE IF NOT EXISTS update_errors (
	id INTEGER PRIMARY KEY,
	client TEXT NOT NULL REFERENCES clients(name) ON DELETE CASCADE,
	checked INTEGER NOT NULL,
	report TEXT NOT NULL CHECK(json_valid(report))
) STRICT;
CREATE INDEX IF NOT EXISTS errors_by_client ON update_errors(client, id DESC);
CREATE TABLE IF NOT EXISTS manual_updates (
	client TEXT NOT NULL REFERENCES clients(name) ON DELETE CASCADE,
	component TEXT NOT NULL,
	id TEXT NOT NULL UNIQUE,
	requested INTEGER NOT NULL,
	started INTEGER NOT NULL DEFAULT 0,
	finished INTEGER NOT NULL DEFAULT 0,
	outcome TEXT NOT NULL DEFAULT '',
	version TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (client, component)
) STRICT;
`

func openDatabase(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(abs), 0750); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("inizializzazione SQLite: %w", err)
	}
	return db, nil
}

func (p accessPolicy) lookup(ctx context.Context, hash string) (string, clientPermissions, error) {
	var name string
	var raw []byte
	var client clientPermissions
	if hash == "" || hash == p.adminHash {
		return "", client, sql.ErrNoRows
	}
	err := p.db.QueryRowContext(ctx, "SELECT name,settings FROM clients WHERE token_sha256=?", hash).Scan(&name, &raw)
	if err != nil {
		return "", client, err
	}
	err = json.Unmarshal(raw, &client)
	return name, client, err
}

func readClients(ctx context.Context, tx *sql.Tx) (map[string]clientPermissions, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name,token_sha256,settings FROM clients")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	clients := make(map[string]clientPermissions)
	for rows.Next() {
		var name string
		var c clientPermissions
		var raw []byte
		if err := rows.Scan(&name, &c.TokenHash, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, err
		}
		clients[name] = c
	}
	return clients, rows.Err()
}

func putClient(ctx context.Context, tx *sql.Tx, name string, c clientPermissions) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO clients(name,token_sha256,settings) VALUES(?,?,?)
	ON CONFLICT(name) DO UPDATE SET token_sha256=excluded.token_sha256, settings=excluded.settings`, name, c.TokenHash, string(data))
	return err
}

type invalidChange struct{ error }

func (p accessPolicy) snapshot(ctx context.Context, match string, change *adminChange) (adminSnapshot, error) {
	var state adminSnapshot
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return state, err
	}
	defer tx.Rollback()
	if change != nil {
		// Take the write lock and check If-Match in the same statement.
		res, err := tx.ExecContext(ctx, `UPDATE state SET revision=lower(hex(randomblob(16))) WHERE id=1 AND '"' || revision || '"' = ?`, match)
		if err != nil {
			return state, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return state, err
		}
		if n != 1 {
			return state, protocol.ErrStale
		}
	}
	var rev string
	if err := tx.QueryRowContext(ctx, "SELECT revision FROM state WHERE id=1").Scan(&rev); err != nil {
		return state, err
	}
	state.Revision = `"` + rev + `"`
	state.Clients, err = readClients(ctx, tx)
	if err != nil {
		return state, err
	}
	if change != nil {
		state.Token, err = change.apply(state.Clients)
		if err == nil {
			err = p.validateClients(state.Clients)
		}
		if err != nil {
			return state, invalidChange{err}
		}
		switch change.Action {
		case "delete":
			_, err = tx.ExecContext(ctx, "DELETE FROM clients WHERE name=?", change.Name)
		case "import":
			for name, c := range state.Clients {
				if err = putClient(ctx, tx, name, c); err != nil {
					break
				}
			}
		default:
			// An agent can claim a new identity only after an administrator
			// revokes the old token in this same transaction.
			if change.Action == "rotate" {
				if _, err = tx.ExecContext(ctx, "DELETE FROM agent_keys WHERE client=?", change.Name); err != nil {
					return state, err
				}
			}
			// A queued action must never carry over to a different plan or token.
			if change.Action != "create" {
				if _, err = tx.ExecContext(ctx, "DELETE FROM manual_updates WHERE client=? AND finished=0", change.Name); err != nil {
					return state, err
				}
			}
			err = putClient(ctx, tx, change.Name, state.Clients[change.Name])
		}
		if err != nil {
			return state, err
		}
	}
	return state, tx.Commit()
}
