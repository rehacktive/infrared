package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/storage"
)

type accessPolicy struct {
	s3        *storage.S3Store
	lifetime  context.Context
	signals   *updateSignals
	db        *sql.DB
	adminHash string
	web       bool
	maxBytes  int64
}

type clientPermissions struct {
	TokenHash string       `yaml:"token_sha256" json:"-"`
	Read      []string     `yaml:"read" json:"read,omitempty"`
	Write     []string     `yaml:"write" json:"write,omitempty"`
	Config    agent.Config `yaml:"-" json:"config"`
}

type clientGrant struct {
	storage.Filter
	config agent.Config
}

func generateToken(w io.Writer, variable string) error {
	token := protocol.RandomToken()
	_, err := fmt.Fprintf(w, "%s=%s\ntoken_sha256: %s\n", variable, token, protocol.TokenHash(token))
	return err
}

func validateClient(name, hash string, seen map[string]bool, lists ...[]string) error {
	if !protocol.ValidName.MatchString(name) || !protocol.ValidDigest.MatchString(hash) {
		return errors.New("ogni client richiede un nome valido e token_sha256")
	}
	if seen[hash] {
		return errors.New("usa un token distinto per ogni client")
	}
	seen[hash] = true
	hasComponents := false
	for _, list := range lists {
		for _, component := range list {
			if !protocol.ValidName.MatchString(component) {
				return fmt.Errorf("componente non valido per %s", name)
			}
			hasComponents = true
		}
	}
	if !hasComponents {
		return fmt.Errorf("specifica almeno un componente per %s", name)
	}
	return nil
}

func (p accessPolicy) validateClients(clients map[string]clientPermissions) error {
	seen := map[string]bool{p.adminHash: true}
	for name, client := range clients {
		if err := validateClient(name, client.TokenHash, seen, client.Read, client.Write); err != nil {
			return err
		}
		if err := client.Config.Validate(client.Read); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func bearerHash(req *http.Request) string {
	token, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	if !ok || !protocol.ValidDigest.MatchString(token) || len(req.Header.Values("Authorization")) != 1 {
		return ""
	}
	return protocol.TokenHash(token)
}
