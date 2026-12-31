package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"infrared/internal/protocol"
	"infrared/internal/secrets"
)

func (m *Manager) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/api/storage", m.status)
	for _, op := range []string{"check", "migrate", "activate", "adopt"} {
		mux.HandleFunc("POST /admin/api/storage/"+op, func(w http.ResponseWriter, r *http.Request) { m.start(w, r, op) })
	}
}

func (m *Manager) status(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.respond(w, 200)
}

func (m *Manager) respond(w http.ResponseWriter, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", fmt.Sprintf("%q", m.state.Revision))
	w.WriteHeader(code)
	view := m.state
	view.SavedKeys = view.S3.auth.box != ""
	view.ActiveKeys = view.Active.auth.box != ""
	view.SameDestination = view.Active == view.destination()
	json.NewEncoder(w).Encode(view)
}

func (m *Manager) start(w http.ResponseWriter, r *http.Request, op string) {
	var draft struct {
		Credentials CredentialInput `json:"credentials"`
		Target      string          `json:"target"`
		S3          S3Options       `json:"s3"`
	}
	if op == "check" {
		if err := protocol.DecodeJSON(http.MaxBytesReader(w, r.Body, 32768), &draft); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		switch draft.Target {
		case "s3":
			draft.S3.Bucket = strings.TrimSpace(draft.S3.Bucket)
			draft.S3.Region = strings.TrimSpace(draft.S3.Region)
			draft.S3.Prefix = strings.Trim(strings.TrimSpace(draft.S3.Prefix), "/")
			draft.S3.Endpoint = strings.TrimRight(strings.TrimSpace(draft.S3.Endpoint), "/")
			if err := draft.S3.validate(); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
		case "disk":
		default:
			http.Error(w, "Archivio non valido.", 400)
			return
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := &m.state
	if st.Pinned != (op == "adopt") {
		http.Error(w, "Archivio impostato da riga di comando.", 409)
		return
	}
	if st.Running {
		http.Error(w, "Operazione già in corso.", 409)
		return
	}
	if rev := r.Header.Get("If-Match"); rev != st.Revision && rev != fmt.Sprintf("%q", st.Revision) {
		http.Error(w, errStorageChanged.Error(), 412)
		return
	}
	if op == "adopt" {
		if err := m.persist(r.Context(), st.Settings); err != nil {
			log.Print(err)
			http.Error(w, "Database non disponibile.", 503)
			return
		}
		m.state.Pinned = true
		m.state.Adopted = true
		m.respond(w, 200)
		return
	}
	if op == "check" {
		next := st.Settings
		next.Target = draft.Target
		if draft.Target == "s3" {
			if err := draft.S3.configureCredentials(r.Context(), m.db, st.S3, draft.Credentials); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			next.S3 = draft.S3
		}
		if err := m.persist(r.Context(), next); err != nil {
			log.Print(err)
			http.Error(w, "Database non disponibile.", 503)
			return
		}
	} else {
		verified := st.Connected && st.Failure == "" && st.Conflicts+st.Failed == 0
		if !verified ||
			(op == "migrate" && st.Pending == 0) ||
			(op == "activate" && (st.Pending != 0 || st.Active == st.destination())) {
			http.Error(w, "Verifica prima la destinazione.", 409)
			return
		}
		if op == "activate" && !m.writes.TryLock() {
			http.Error(w, "Pubblicazione in corso. Riprova tra poco.", 409)
			return
		}
	}
	m.state = State{Settings: st.Settings, Revision: st.Revision, Running: true, Phase: op}
	m.respond(w, http.StatusAccepted)
	go m.execute(op, m.state.Settings)
}

// Jobs belong to the server, so leaving the page doesn't interrupt a transfer.
func (m *Manager) execute(op string, settings Settings) {
	if op == "activate" {
		defer m.writes.Unlock()
	}
	ctx := m.ctx
	var next *S3Store
	var err error
	reason := "disk"
	if settings.Target == "s3" {
		reason = "connect"
		next, err = settings.S3.Open(ctx)
		if err == nil && next == nil {
			err = errors.New("bucket mancante")
		}
	}
	if err == nil {
		err = m.inspect(ctx, next, op)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.Running = false
	if err != nil {
		log.Printf("storage %s: %v", op, err)
		switch {
		case m.state.Connected:
			reason = "catalog"
		case errors.Is(err, errS3Key):
			reason = "key"
		case S3Code(err, "NoSuchBucket"):
			reason = "missing"
		case S3Code(err, "AccessDenied") || S3Code(err, "InvalidAccessKeyId") || S3Code(err, "SignatureDoesNotMatch") || S3Code(err, "ExpiredToken") || S3Code(err, "InvalidToken"):
			reason = "denied"
		}
		m.state.Failure = reason
		return
	}
	if op != "activate" || m.state.Pending+m.state.Failed+m.state.Conflicts != 0 {
		return
	}
	settings.Active = settings.destination()
	if err = m.persist(ctx, settings); err != nil {
		log.Print(err)
		m.state.Failure = "database"
		return
	}
	m.bucket = next
	m.mount(next)
	m.state.Phase = "activated"
	log.Printf("admin: archivio attivo %s", settings.Target)
}

func (m *Manager) inspect(ctx context.Context, dst *S3Store, op string) error {
	if dst != nil {
		probe, stop := context.WithTimeout(ctx, 30*time.Second)
		_, err := dst.Client.ListObjectsV2(probe, &s3.ListObjectsV2Input{Bucket: dst.bucket, Prefix: &dst.prefix, MaxKeys: aws.Int32(1)})
		stop()
		if err != nil {
			return err
		}
	} else if info, err := os.Stat(string(m.src)); err != nil {
		return err
	} else if !info.IsDir() {
		return errors.New("directory locale non valida")
	}
	m.mu.Lock()
	m.state.Connected = true
	m.mu.Unlock()

	// Activation remounts this server only after the final scan. In particular,
	// the disk is the destination when S3 is live, never an implicit source.
	job := releaseMigration{
		source: Repository{Disk: m.src, Remote: m.bucket},
		target: Repository{Disk: m.src, Remote: dst},
	}
	// Replacing expired credentials for the same catalog only needs the new client.
	if dst != nil && m.bucket != nil && dst.Options.Bucket == m.bucket.Options.Bucket && dst.prefix == m.bucket.prefix && dst.Options.Endpoint == m.bucket.Options.Endpoint {
		job.source.Remote = dst
	}
	versions, err := job.versions(ctx)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.state.Total = len(versions)
	m.mu.Unlock()
	return job.scan(ctx, versions, op != "migrate", func(name, version string, existing bool, err error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		switch {
		case err != nil:
			if errors.Is(err, errS3Conflict) || errors.Is(err, errDiskConflict) || errors.Is(err, secrets.ErrSecretType) {
				m.state.Conflicts++
			} else {
				m.state.Failed++
			}
			if len(m.state.Issues) < 50 {
				m.state.Issues = append(m.state.Issues, name+"@"+version)
			}
			log.Printf("storage %s %s@%s: %v", op, name, version, err)
		case !existing && op != "migrate":
			m.state.Pending++
		default:
			m.state.Verified++
		}
	})
}
