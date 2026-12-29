package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"filippo.io/age"
)

var (
	errSecretKey     = errors.New("chiave age locale mancante o non valida. Controlla INFRARED_AGE_KEY_FILE e i permessi 0600")
	errSecretDecrypt = errors.New("decifratura del Secret fallita. Verifica destinatari e integrità del file age")
)

// Keep plaintext digests in memory only. Recheck the installed file on every
// poll, and invalidate the cache when either the release or the identity changes.
type secretFingerprint struct {
	ciphertext string
	identity   [32]byte
	size       int64
	digest     string
}

func localIdentities(out string) ([]age.Identity, [32]byte, error) {
	path := os.Getenv("INFRARED_AGE_KEY_FILE")
	if path == "" {
		path = "/etc/infrared/age.key"
	}
	var empty [32]byte
	f, err := os.Open(path)
	if err != nil {
		return nil, empty, errSecretKey
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || (info.Mode().Perm() != 0600 && info.Mode().Perm() != 0400) || info.Size() > 1<<20 {
		return nil, empty, errSecretKey
	}
	if dest, err := os.Stat(out); err == nil && os.SameFile(info, dest) {
		return nil, empty, errSecretKey
	}
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return nil, empty, errSecretKey
	}
	defer clear(data)
	ids, err := age.ParseIdentities(bytes.NewReader(data))
	if err != nil {
		return nil, empty, errSecretKey
	}
	return ids, sha256.Sum256(data), nil
}

func (c *client) installSecret(ctx context.Context, t target, r release) (bool, error) {
	t.mode = 0600
	ids, identity, err := localIdentities(t.out)
	if err != nil {
		return false, err
	}
	if cached, ok := c.installedSecrets.Load(r.Name); ok {
		prev := cached.(secretFingerprint)
		if prev.ciphertext == r.SHA256 && prev.identity == identity {
			if current, err := t.current(prev.size, prev.digest); err != nil || current {
				return false, err
			}
		}
	}
	dir := filepath.Dir(t.out)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return false, err
	}
	path, err := c.download(ctx, r, dir)
	if err != nil {
		return false, err
	}
	defer os.Remove(path)
	src, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer src.Close()
	plaintext, err := age.Decrypt(src, ids...)
	if err != nil {
		return false, errSecretDecrypt
	}
	tmp, err := os.CreateTemp(dir, ".infrared-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	hash := sha256.New()
	// age authenticates the final chunk only when the stream reaches EOF.
	size, err := io.Copy(io.MultiWriter(tmp, hash), plaintext)
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		var diskError *os.PathError
		if errors.As(err, &diskError) {
			return false, err
		}
		return false, errSecretDecrypt
	}
	if closeErr != nil {
		return false, closeErr
	}
	state := secretFingerprint{r.SHA256, identity, size, hex.EncodeToString(hash.Sum(nil))}
	current, err := t.current(size, state.digest)
	if err != nil {
		return false, err
	}
	if !current {
		if _, err := t.replace(ctx, tmp.Name()); err != nil {
			return false, err
		}
	}
	c.installedSecrets.Store(r.Name, state)
	return !current, nil
}
