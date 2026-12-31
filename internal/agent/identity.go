package agent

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

	"infrared/internal/protocol"
	"infrared/internal/secrets"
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

func PublicKey() (string, error) {
	if err := secrets.EnsureIdentity(ageKeyPath()); err != nil {
		return "", ErrSecretKey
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
		return "", ErrSecretKey
	}
}

func (c *Client) registerAgeKey(ctx context.Context) error {
	key, err := PublicKey()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	data, err := json.Marshal(protocol.KeyRegistration{PublicKey: key})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/age-key", bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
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
