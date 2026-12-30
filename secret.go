package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"filippo.io/age"
)

var (
	errManualSecret  = errors.New("Secret con password riservato al download manuale")
	errInvalidSecret = errors.New("Secret non valido. Cifra il file con age in formato binario prima del caricamento.")
	errSecretType    = errors.New("Tipo incompatibile. Usa un nome distinto per i Secret e mantieni il tipo per tutte le versioni.")
)

// Inspect the binary age envelope before staging any bytes. Only the recipient
// can authenticate the header and payload. Replay any read-ahead byte for byte.
func secretReader(src io.Reader, password bool) (io.Reader, error) {
	var prefix bytes.Buffer
	const maxHeader = 1 << 20
	reader := io.TeeReader(io.LimitReader(src, maxHeader+32), &prefix)
	header, err := age.ExtractHeader(reader)
	if err != nil || len(header) > maxHeader || !bytes.HasPrefix(header, []byte("age-encryption.org/v1\n-> ")) {
		return nil, errInvalidSecret
	}
	// age requires the scrypt recipient to be the only stanza in password mode.
	count := bytes.Count(header, []byte("\n-> scrypt "))
	if password {
		if count != 1 || bytes.Count(header, []byte("\n-> ")) != 1 {
			return nil, errInvalidSecret
		}
	} else if count != 0 {
		return nil, errInvalidSecret
	}
	// age v1 requires a 16-byte nonce and at least one 16-byte authentication tag.
	if prefix.Len() < len(header)+32 {
		if _, err := io.CopyN(io.Discard, reader, int64(len(header)+32-prefix.Len())); err != nil {
			return nil, errInvalidSecret
		}
	}
	if !bytes.HasPrefix(prefix.Bytes(), header) {
		return nil, errInvalidSecret
	}
	return io.MultiReader(&prefix, src), nil
}

func (s store) publishFile(r release, src io.Reader, verify func(int64) error) (release, error) {
	if r.Secret {
		if r.Image != "" || r.ImageID != "" {
			return r, errInvalidSecret
		}
		var err error
		src, err = secretReader(src, r.PasswordProtected)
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

func (r release) componentType() string {
	if r.PasswordProtected {
		return "secret-password"
	}
	if r.Secret {
		return "secret"
	}
	return "file"
}

func (s store) manualOnly(name string) bool {
	if !validName.MatchString(name) {
		return false
	}
	data, err := os.ReadFile(filepath.Join(string(s), name, ".infrared-type"))
	return err == nil && string(data) == "secret-password"
}

func (s repository) checkPlanSecrets(ctx context.Context, config agentConfig) error {
	for _, file := range config.Builds {
		if err := s.checkAutomatic(ctx, file.Name); err != nil {
			return err
		}
	}
	for _, image := range config.Images {
		if err := s.checkAutomatic(ctx, image.Name); err != nil {
			return err
		}
	}
	return nil
}

func checkSecretType(dir string, r release) error {
	data, err := os.ReadFile(filepath.Join(dir, ".infrared-type"))
	if err != nil {
		return err
	}
	if string(data) != r.componentType() {
		return errSecretType
	}
	return nil
}

// Claim a component's type atomically across local and HTTP publishers. The
// marker outlives version deletion so a later push cannot downgrade a Secret.
func lockSecretType(dir, stage string, r release) error {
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
			if validVersion.MatchString(entry.Name()) {
				return errSecretType
			}
		}
	}
	tmp := filepath.Join(stage, "type")
	if err := os.WriteFile(tmp, []byte(r.componentType()), 0600); err != nil {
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
