package storage

import (
	"io"
	"os"
	"path/filepath"

	"infrared/internal/protocol"
	"infrared/internal/secrets"
)

func (s Disk) PublishFile(r protocol.Release, src io.Reader, verify func(int64) error) (protocol.Release, error) {
	if r.Secret {
		if r.Image != "" || r.ImageID != "" {
			return r, secrets.ErrInvalidSecret
		}
		var err error
		src, err = secrets.Reader(src, r.PasswordProtected)
		if err != nil {
			return r, err
		}
	}
	return s.stageRelease(r, func(w io.Writer) error {
		n, err := io.Copy(w, src)
		if err == nil && verify != nil {
			return verify(n)
		}
		return err
	})
}

func (s Disk) manualOnly(name string) bool {
	if !protocol.ValidName.MatchString(name) {
		return false
	}
	data, err := os.ReadFile(filepath.Join(string(s), name, ".infrared-type"))
	return err == nil && string(data) == "secret-password"
}

func checkSecretType(dir string, r protocol.Release) error {
	data, err := os.ReadFile(filepath.Join(dir, ".infrared-type"))
	if err != nil {
		return err
	}
	if string(data) != r.ComponentType() {
		return secrets.ErrSecretType
	}
	return nil
}

// Claim a component's type atomically across local and HTTP publishers. The
// marker outlives version deletion so a later push cannot downgrade a Secret.
func LockSecretType(dir, stage string, r protocol.Release) error {
	marker := filepath.Join(dir, ".infrared-type")
	if err := checkSecretType(dir, r); !os.IsNotExist(err) {
		return err
	}
	// Pre-existing releases from before Secret support are ordinary files.
	if r.Secret {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if protocol.ValidVersion.MatchString(entry.Name()) {
				return secrets.ErrSecretType
			}
		}
	}
	tmp := filepath.Join(stage, "type")
	if err := os.WriteFile(tmp, []byte(r.ComponentType()), 0600); err != nil {
		return err
	}
	if err := os.Link(tmp, marker); err != nil && !os.IsExist(err) {
		return err
	}
	if err := os.Remove(tmp); err != nil {
		return err
	}
	return checkSecretType(dir, r)
}
