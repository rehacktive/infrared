package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

type pushPolicy struct {
	path     string
	maxBytes int64
}

type publisher struct {
	TokenHash  string   `yaml:"token_sha256"`
	Components []string `yaml:"components"`
}

func tokenHash(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func generatePushToken(w io.Writer) error {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return err
	}
	token := hex.EncodeToString(secret[:])
	_, err := fmt.Fprintf(w, "INFRARED_PUSH_TOKEN=%s\ntoken_sha256: %s\n", token, tokenHash(token))
	return err
}

func (p pushPolicy) publishers(readToken string) (map[string]publisher, error) {
	var clients map[string]publisher
	if err := decodeYAML(p.path, &clients); err != nil {
		// Parser errors can contain fragments of credentials.
		return nil, errors.New("file dei publisher illeggibile o YAML non valido")
	}
	seen := make(map[string]bool)
	for name, client := range clients {
		if !validName.MatchString(name) || !validDigest.MatchString(client.TokenHash) || len(client.Components) == 0 {
			return nil, errors.New("ogni publisher richiede un nome valido, token_sha256 e components")
		}
		if client.TokenHash == tokenHash(readToken) || seen[client.TokenHash] {
			return nil, errors.New("usa token distinti per la lettura e per ogni publisher")
		}
		seen[client.TokenHash] = true
		for _, component := range client.Components {
			if !validName.MatchString(component) {
				return nil, fmt.Errorf("componente non valido per %s", name)
			}
		}
	}
	return clients, nil
}

func authorizePush(req *http.Request, clients map[string]publisher) (string, int) {
	token, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	if !ok || !validDigest.MatchString(token) || len(req.Header.Values("Authorization")) != 1 {
		return "", http.StatusUnauthorized
	}
	digest := tokenHash(token)
	for name, client := range clients {
		if subtle.ConstantTimeCompare([]byte(digest), []byte(client.TokenHash)) == 1 {
			if !slices.Contains(client.Components, req.PathValue("name")) {
				return "", http.StatusForbidden
			}
			return name, http.StatusOK
		}
	}
	return "", http.StatusUnauthorized
}
