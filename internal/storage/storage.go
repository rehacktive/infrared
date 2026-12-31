package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"infrared/internal/protocol"
)

// The proposed destination can be edited without changing a running server.
// Empty Active means disk. S3 retains the last bucket even after a return to disk.
type Settings struct {
	Active S3Options `json:"active"`
	Target string    `json:"target"`
	S3     S3Options `json:"s3"`
}

// Keep sealed credentials out of the admin API, including its initial
// asynchronous responses. Only this persistence type serializes the boxes.
type storedSettings struct {
	Settings
	ActiveBox string `json:"active_box,omitempty"`
	DraftBox  string `json:"draft_box,omitempty"`
}

func ReadStorage(ctx context.Context, db *sql.DB) (Settings, string, error) {
	var raw, revision string
	var settings Settings
	err := db.QueryRowContext(ctx, "SELECT settings, revision FROM storage WHERE id=1").Scan(&raw, &revision)
	if err != nil {
		return settings, "", err
	}
	var row storedSettings
	if err := protocol.DecodeJSON(strings.NewReader(raw), &row); err != nil {
		return settings, "", err
	}
	settings = row.Settings
	if row.ActiveBox != "" || row.DraftBox != "" {
		path, err := s3KeyPath(ctx, db)
		if err != nil {
			return settings, "", err
		}
		if row.DraftBox != "" {
			settings.S3.auth = savedS3Credentials{box: row.DraftBox, path: path}
		}
		if row.ActiveBox != "" {
			settings.Active.auth = savedS3Credentials{box: row.ActiveBox, path: path}
		}
	}
	if settings.Target == "" {
		settings.Target = "disk"
	}
	return settings, revision, nil
}

func CLISettings(ctx context.Context, data, dbPath string) (Settings, error) {
	if dbPath == "" {
		dbPath = filepath.Join(data, "infrared.db")
		if _, err := os.Stat(dbPath); os.IsNotExist(err) {
			return Settings{}, nil
		}
	} else if _, err := os.Stat(dbPath); err != nil {
		return Settings{}, err
	}
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		return Settings{}, err
	}
	// A local CLI command only needs to read a snapshot. Schema changes belong
	// to the server, including upgrades from older databases without storage.
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return Settings{}, err
	}
	defer db.Close()
	var exists bool
	if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='storage')").Scan(&exists); err != nil || !exists {
		return Settings{}, err
	}
	settings, _, err := ReadStorage(ctx, db)
	return settings, err
}

type Manager struct {
	ctx context.Context
	src Disk
	db  *sql.DB
	// Each request uses a single catalog. Drain publishers before the final
	// check, then swap all release and plan handlers in one operation.
	writes  sync.RWMutex
	handler atomic.Pointer[http.ServeMux]
	mount   func(*S3Store)
	mu      sync.Mutex
	bucket  *S3Store
	state   State
}

type State struct {
	Settings
	SavedKeys       bool     `json:"saved_keys"`
	ActiveKeys      bool     `json:"active_keys"`
	SameDestination bool     `json:"same_destination"`
	Revision        string   `json:"revision"`
	Adopted         bool     `json:"adopted"`
	Pinned          bool     `json:"pinned"`
	Phase           string   `json:"phase"`
	Running         bool     `json:"running"`
	Connected       bool     `json:"connected"`
	Total           int      `json:"total"`
	Pending         int      `json:"pending"`
	Verified        int      `json:"verified"`
	Conflicts       int      `json:"conflicts"`
	Failed          int      `json:"failed"`
	Issues          []string `json:"issues,omitempty"`
	Failure         string   `json:"failure,omitempty"`
}

// NewManager builds the initial routes and swaps in a fresh set whenever
// the active repository changes. Each request uses a single repository.
func NewManager(ctx context.Context, src Disk, db *sql.DB, override *S3Store, build func(Repository, *Manager) *http.ServeMux) (*Manager, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	settings, rev, err := ReadStorage(ctx, db)
	if err != nil {
		return nil, err
	}
	saved := settings
	bucket := override
	if bucket != nil {
		settings = Settings{Active: bucket.Options, Target: "s3", S3: bucket.Options}
	} else if settings.Active.Bucket != "" {
		bucket, err = settings.Active.Open(ctx)
		if err != nil {
			return nil, err
		}
	}
	m := &Manager{ctx: ctx, src: src, db: db, bucket: bucket}
	m.state = State{Settings: settings, Revision: rev, Pinned: override != nil,
		Adopted: override != nil && saved == settings, Phase: "idle"}
	m.mount = func(remote *S3Store) {
		m.handler.Store(build(Repository{Disk: src, Remote: remote}, m))
	}
	m.mount(bucket)
	return m, nil
}

func (s Settings) destination() S3Options {
	if s.Target == "s3" {
		return s.S3
	}
	return S3Options{}
}

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut || r.Method == http.MethodDelete {
		if !m.writes.TryRLock() {
			http.Error(w, "Attivazione archivio in corso.", http.StatusServiceUnavailable)
			return
		}
		defer m.writes.RUnlock()
	}
	m.handler.Load().ServeHTTP(w, r)
}

var errStorageChanged = errors.New("Configurazione archivio cambiata. Ricarica le impostazioni.")

// A stale tab cannot replace another administrator's target or activate it.
func (m *Manager) persist(ctx context.Context, next Settings) error {
	data, err := json.Marshal(storedSettings{Settings: next, ActiveBox: next.Active.auth.box, DraftBox: next.S3.auth.box})
	if err != nil {
		return err
	}
	rev := protocol.RandomToken()
	result, err := m.db.ExecContext(ctx, "UPDATE storage SET settings=?, revision=? WHERE id=1 AND revision=?", string(data), rev, m.state.Revision)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return errStorageChanged
	}
	m.state = State{Settings: next, Revision: rev, Phase: "idle"}
	return nil
}
