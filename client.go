package main

import (
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

func (c *client) download(ctx context.Context, r release, dir string) (string, error) {
	body, err := c.get(ctx, "/v1/files/"+r.Name+"/"+r.Version)
	if err != nil {
		return "", err
	}
	defer body.Close()

	f, err := os.CreateTemp(dir, ".infrared-*")
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(body, r.Size+1))
	if err == nil && (n != r.Size || hex.EncodeToString(hash.Sum(nil)) != r.SHA256) {
		err = errors.New("download rifiutato, dimensione o SHA-256 diversi dal catalogo")
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

type target struct {
	activation
	command       string
	name, version string
	out           string
	mode          os.FileMode
}

func (t target) current(size int64, digest string) (bool, error) {
	info, err := os.Lstat(t.out)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s deve essere un file regolare", t.out)
	}
	if info.Size() != size || info.Mode().Perm() != t.mode {
		return false, nil
	}
	f, err := os.Open(t.out)
	if err != nil {
		return false, err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(hash.Sum(nil)) == digest, nil
}

func checkBinary(path string) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return fmt.Errorf("binario Go non valido: %w", err)
	}
	settings := make(map[string]string)
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	if info.Path != "infrared" || settings["GOOS"] != runtime.GOOS || settings["GOARCH"] != runtime.GOARCH {
		return fmt.Errorf("serve un binario infrared per %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	return nil
}

func (c *client) apply(ctx context.Context, t target, r release) (bool, error) {
	if r.PasswordProtected {
		return false, errManualSecret
	}
	if r.Secret {
		if t.command != "install" || t.mode&0111 != 0 {
			return false, errors.New("un Secret richiede una destinazione non eseguibile")
		}
		return c.installSecret(ctx, t, r)
	}
	if t.command == "load" {
		if r.Image == "" {
			return false, errors.New("usa install per una build")
		}
		id, err := imageID(ctx, r.Image)
		if err != nil {
			return false, err
		}
		if id == r.ImageID {
			return false, nil
		}
		path, err := c.download(ctx, r, "")
		if err != nil {
			return false, err
		}
		defer os.Remove(path)
		if err := loadImage(ctx, r, path); err != nil {
			return false, err
		}
		return true, nil
	}
	if r.Image != "" {
		return false, errors.New("usa load per una immagine Docker")
	}
	current, err := t.current(r.Size, r.SHA256)
	if err != nil || current {
		return false, err
	}
	dir := filepath.Dir(t.out)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return false, err
	}
	path, err := c.download(ctx, r, dir)
	if err != nil {
		return false, err
	}
	defer os.Remove(path)
	if t.command == "self-update" {
		if err := checkBinary(path); err != nil {
			return false, err
		}
	}
	return t.replace(ctx, path)
}

func (t target) replace(ctx context.Context, path string) (bool, error) {
	if err := os.Chmod(path, t.mode); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := os.Rename(path, t.out); err != nil {
		return false, err
	}
	return true, nil
}
