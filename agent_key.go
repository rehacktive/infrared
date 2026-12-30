package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"filippo.io/age"
)

func ageKeyPath() string {
	if path := os.Getenv("INFRARED_AGE_KEY_FILE"); path != "" {
		return path
	}
	const legacy = "/etc/infrared/age.key"
	if _, err := os.Lstat(legacy); os.IsNotExist(err) && os.Geteuid() != 0 {
		if dir, err := os.UserConfigDir(); err == nil {
			return filepath.Join(dir, "infrared", "age.key")
		}
	}
	return legacy
}

// Link a complete file into place without replacing an identity created by
// another process. A corrupt file must never trigger automatic key rotation.
func ensureAgentIdentity(path string) error {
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

func agentPublicKey() (string, error) {
	if err := ensureAgentIdentity(ageKeyPath()); err != nil {
		return "", errSecretKey
	}
	ids, _, err := localIdentities("")
	if err != nil {
		return "", err
	}
	// The first native identity is the enrollment key. Other identities
	// are still available for previously published releases during rotation.
	switch key := ids[0].(type) {
	case *age.X25519Identity:
		return key.Recipient().String(), nil
	case *age.HybridIdentity:
		return key.Recipient().String(), nil
	default:
		return "", errSecretKey
	}
}

type keyRegistration struct {
	PublicKey string `json:"age_public_key"`
}

func (c *client) registerAgeKey(ctx context.Context) error {
	key, err := agentPublicKey()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	data, err := json.Marshal(keyRegistration{PublicKey: key})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/age-key", bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		log.Printf("chiave pubblica age registrata: %s", key)
		return nil
	case http.StatusConflict:
		return errors.New("chiave age diversa da quella registrata. Verifica la chiave nella console prima di rigenerare il token")
	default:
		return fmt.Errorf("registrazione chiave age: %s", resp.Status)
	}
}

func validAgentKey(key string) bool {
	if pub, err := age.ParseX25519Recipient(key); err == nil {
		return pub.String() == key
	}
	pub, err := age.ParseHybridRecipient(key)
	return err == nil && pub.String() == key
}

func (p accessPolicy) registerAgentKey(w http.ResponseWriter, r *http.Request, name string, _ clientGrant) {
	var key keyRegistration
	if decodeJSON(http.MaxBytesReader(w, r.Body, 8192), &key) != nil || !validAgentKey(key.PublicKey) {
		http.Error(w, "Chiave pubblica age non valida.", http.StatusBadRequest)
		return
	}
	// Bind enrollment to the original bearer even if it is revoked after
	// authorization. The first public key wins, identical retries succeed.
	res, err := p.db.ExecContext(r.Context(), `INSERT INTO agent_keys(client, public_key)
		SELECT name,? FROM clients WHERE name=? AND token_sha256=?
		ON CONFLICT(client) DO UPDATE SET public_key=excluded.public_key
		WHERE agent_keys.public_key=excluded.public_key`, key.PublicKey, name, bearerHash(r))
	if err != nil {
		log.Print(err)
		http.Error(w, "Registrazione chiave non disponibile.", http.StatusServiceUnavailable)
		return
	}
	count, err := res.RowsAffected()
	if err != nil {
		http.Error(w, "Registrazione chiave non disponibile.", http.StatusServiceUnavailable)
		return
	}
	if count == 0 {
		http.Error(w, "Chiave incompatibile con la registrazione corrente.", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
