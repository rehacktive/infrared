package main

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

type accessPolicy struct {
	s3        *s3Store
	signals   *updateSignals
	db        *sql.DB
	adminHash string
	web       bool
	maxBytes  int64
}

type clientPermissions struct {
	TokenHash string      `yaml:"token_sha256" json:"-"`
	Read      []string    `yaml:"read" json:"read,omitempty"`
	Write     []string    `yaml:"write" json:"write,omitempty"`
	Config    agentConfig `yaml:"-" json:"config"`
}

type clientGrant struct {
	config      agentConfig
	Components  []string
	fullCatalog bool
}

func (g clientGrant) allows(component string) bool {
	return g.fullCatalog || slices.Contains(g.Components, component)
}

func tokenHash(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func randomToken() string {
	var secret [32]byte
	rand.Read(secret[:])
	return hex.EncodeToString(secret[:])
}

func generateToken(w io.Writer, variable string) error {
	token := randomToken()
	_, err := fmt.Fprintf(w, "%s=%s\ntoken_sha256: %s\n", variable, token, tokenHash(token))
	return err
}

func validateClient(name, hash string, seen map[string]bool, lists ...[]string) error {
	if !validName.MatchString(name) || !validDigest.MatchString(hash) {
		return errors.New("ogni client richiede un nome valido e token_sha256")
	}
	if seen[hash] {
		return errors.New("usa un token distinto per ogni client")
	}
	seen[hash] = true
	hasComponents := false
	for _, list := range lists {
		for _, component := range list {
			if !validName.MatchString(component) {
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
		if err := client.Config.validate(client.Read); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func bearerHash(req *http.Request) string {
	token, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	if !ok || !validDigest.MatchString(token) || len(req.Header.Values("Authorization")) != 1 {
		return ""
	}
	return tokenHash(token)
}
