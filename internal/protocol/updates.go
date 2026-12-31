package protocol

import (
	"errors"
	"time"
)

const (
	QueueTTL = 10 * time.Minute
	runTTL   = time.Hour
)

type ManualUpdate struct {
	ID        string `json:"id"`
	Component string `json:"component"`
	Requested int64  `json:"requested"`
	Started   int64  `json:"started,omitempty"`
	Finished  int64  `json:"finished,omitempty"`
	Outcome   string `json:"outcome"`
	Version   string `json:"version,omitempty"`
}

func (m ManualUpdate) Status(now int64) string {
	if m.Finished != 0 {
		return m.Outcome
	}
	if m.Started != 0 {
		if now-m.Started >= runTTL.Milliseconds() {
			return "expired"
		}
		return "running"
	}
	if now-m.Requested >= QueueTTL.Milliseconds() {
		return "expired"
	}
	return "queued"
}

// The agent supplies only the outcome. The authenticated request supplies the
// client identity, and the server supplies all timestamps.
type UpdateReport struct {
	RequestID string `json:"request_id,omitempty"`
	Changed   bool   `json:"changed,omitempty"`
	Name      string `json:"name,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Version   string `json:"version,omitempty"`
	Stage     string `json:"stage"`
	Error     string `json:"error,omitempty"`
}

func (u UpdateReport) Valid() bool {
	if u.RequestID != "" && (!ValidDigest.MatchString(u.RequestID) || u.Stage == "config" || u.Kind == "self-update") {
		return false
	}
	if len(u.Error) > 1024 || u.Version != "" && !ValidVersion.MatchString(u.Version) {
		return false
	}
	if u.Stage == "config" {
		return u.Name == "" && u.Kind == "" && u.Version == ""
	}
	if !ValidName.MatchString(u.Name) || (u.Kind != "install" && u.Kind != "load" && u.Kind != "self-update") {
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

type KeyRegistration struct {
	PublicKey string `json:"age_public_key"`
}

var ErrStale = errors.New("I dati sono cambiati. Ricarica i client prima di salvare.")
