package secrets

import (
	"fmt"
	"os"
	"path/filepath"

	"filippo.io/age"
)

// Link a complete file into place without replacing an identity created by
// another process. A corrupt file must never trigger automatic key rotation.
func EnsureIdentity(path string) error {
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	key, err := age.GenerateX25519Identity()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".age-key-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = fmt.Fprintln(tmp, key.String()); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Link(tmp.Name(), path); err != nil && !os.IsExist(err) {
		return err
	}
	return nil
}
