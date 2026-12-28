package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
)

type accessPolicy struct {
	adminHash  string
	clients    string
	readers    string
	publishers string
	maxBytes   int64
}

type clientPermissions struct {
	TokenHash string   `yaml:"token_sha256" json:"-"`
	Read      []string `yaml:"read,omitempty" json:"read,omitempty"`
	Write     []string `yaml:"write,omitempty" json:"write,omitempty"`
}

type clientGrant struct {
	TokenHash   string   `yaml:"token_sha256"`
	Components  []string `yaml:"components"`
	fullCatalog bool
}

func (g clientGrant) allows(component string) bool {
	return g.fullCatalog || slices.Contains(g.Components, component)
}

type grants map[string]clientGrant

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

func (p accessPolicy) loadClients() (map[string]clientPermissions, []byte, error) {
	data, err := os.ReadFile(p.clients)
	var clients map[string]clientPermissions
	if err != nil || decodeYAMLReader(bytes.NewReader(data), &clients) != nil || clients == nil {
		// Parser errors can contain fragments of credentials.
		return nil, nil, fmt.Errorf("file dei permessi %s illeggibile o YAML non valido", p.clients)
	}
	if err := p.validateClients(clients); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", p.clients, err)
	}
	return clients, data, nil
}

func (p accessPolicy) validateClients(clients map[string]clientPermissions) error {
	seen := map[string]bool{p.adminHash: true}
	for name, client := range clients {
		if err := validateClient(name, client.TokenHash, seen, client.Read, client.Write); err != nil {
			return err
		}
	}
	return nil
}

func loadGrants(path string) (grants, error) {
	var clients grants
	if err := decodeYAML(path, &clients); err != nil || clients == nil {
		return nil, fmt.Errorf("file dei permessi %s illeggibile o YAML non valido", path)
	}
	seen := make(map[string]bool)
	for name, client := range clients {
		if err := validateClient(name, client.TokenHash, seen, client.Components); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return clients, nil
}

func (p accessPolicy) readGrants(shared string) (grants, error) {
	if p.readers != "" {
		return loadGrants(p.readers)
	}
	if shared == "" {
		return nil, errors.New("imposta INFRARED_TOKEN o specifica -readers")
	}
	return grants{"shared": {TokenHash: tokenHash(shared), fullCatalog: true}}, nil
}

func (p accessPolicy) permissions(shared string) (grants, grants, error) {
	if p.clients != "" {
		clients, _, err := p.loadClients()
		if err != nil {
			return nil, nil, err
		}
		readers, publishers := make(grants), make(grants)
		for name, client := range clients {
			readers[name] = clientGrant{TokenHash: client.TokenHash, Components: client.Read}
			publishers[name] = clientGrant{TokenHash: client.TokenHash, Components: client.Write}
		}
		return readers, publishers, nil
	}
	// Legacy files have separate credentials. Keep reads available when
	// the publisher file becomes unreadable.
	readers, err := p.readGrants(shared)
	if err != nil || p.publishers == "" {
		return readers, nil, err
	}
	publishers, err := loadGrants(p.publishers)
	if err != nil {
		return readers, nil, err
	}
	hashes := make(map[string]bool, len(readers))
	for _, reader := range readers {
		hashes[reader.TokenHash] = true
	}
	for _, publisher := range publishers {
		if hashes[publisher.TokenHash] {
			return nil, nil, errors.New("usa token distinti per lettura e pubblicazione")
		}
	}
	return readers, publishers, nil
}

func (clients grants) authenticate(req *http.Request) (string, clientGrant) {
	token, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" || len(req.Header.Values("Authorization")) != 1 {
		return "", clientGrant{}
	}
	digest := tokenHash(token)
	for name, client := range clients {
		if subtle.ConstantTimeCompare([]byte(digest), []byte(client.TokenHash)) == 1 {
			if !client.fullCatalog && !validDigest.MatchString(token) {
				return "", clientGrant{}
			}
			return name, client
		}
	}
	return "", clientGrant{}
}
