package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"

	"filippo.io/age"
)

var (
	errInvalidSecret = errors.New("Secret non valido. Cifra il file con age in formato binario prima del caricamento.")
	errSecretType    = errors.New("Tipo incompatibile. Usa un nome distinto per i Secret e mantieni il tipo per tutte le versioni.")
)

// Inspect the binary age envelope before staging any bytes. Only the recipient
// can authenticate the header and payload. Replay any read-ahead byte for byte.
func secretReader(src io.Reader) (io.Reader, error) {
	var prefix bytes.Buffer
	const maxHeader = 1 << 20
	reader := io.TeeReader(io.LimitReader(src, maxHeader+32), &prefix)
	header, err := age.ExtractHeader(reader)
	if err != nil || len(header) > maxHeader || !bytes.HasPrefix(header, []byte("age-encryption.org/v1\n-> ")) {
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
		src, err = secretReader(src)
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

func componentType(secret bool) string {
	if secret {
		return "secret"
	}
	return "file"
}

func checkSecretType(dir string, secret bool) error {
	data, err := os.ReadFile(filepath.Join(dir, ".infrared-type"))
	if err != nil {
		return err
	}
	if string(data) != componentType(secret) {
		return errSecretType
	}
	return nil
}

// Claim a component's type atomically across local and HTTP publishers. The
// marker outlives version deletion so a later push cannot downgrade a Secret.
func lockSecretType(dir, stage string, secret bool) error {
	marker := filepath.Join(dir, ".infrared-type")
	if err := checkSecretType(dir, secret); !os.IsNotExist(err) {
		return err
	}
	// Pre-existing releases from before Secret support are ordinary files.
	if secret {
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
	if err := os.WriteFile(tmp, []byte(componentType(secret)), 0600); err != nil {
		return err
	}
	if err := os.Link(tmp, marker); err != nil && !os.IsExist(err) {
		return err
	}
	if err := os.Remove(tmp); err != nil {
		return err
	}
	return checkSecretType(dir, secret)
}
