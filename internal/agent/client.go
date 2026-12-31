package agent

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

	"infrared/internal/protocol"
	"infrared/internal/secrets"
)

func (c *Client) download(ctx context.Context, r protocol.Release, dir string) (string, error) {
	body, err := c.Get(ctx, "/v1/files/"+r.Name+"/"+r.Version)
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

type Target struct {
	activation
	Command       string
	Name, version string
	Out           string
	Mode          os.FileMode
}

func (t Target) current(size int64, digest string) (bool, error) {
	info, err := os.Lstat(t.Out)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s deve essere un file regolare", t.Out)
	}
	if info.Size() != size || info.Mode().Perm() != t.Mode {
		return false, nil
	}
	f, err := os.Open(t.Out)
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

func (c *Client) Apply(ctx context.Context, t Target, r protocol.Release) (bool, error) {
	if r.PasswordProtected {
		return false, secrets.ErrManualSecret
	}
	if r.Secret {
		if t.Command != "install" || t.Mode&0111 != 0 {
			return false, errors.New("un Secret richiede una destinazione non eseguibile")
		}
		return c.installSecret(ctx, t, r)
	}
	if t.Command == "load" {
		if r.Image == "" {
			return false, errors.New("usa install per una build")
		}
		id, err := ImageID(ctx, r.Image)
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
	dir := filepath.Dir(t.Out)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return false, err
	}
	path, err := c.download(ctx, r, dir)
	if err != nil {
		return false, err
	}
	defer os.Remove(path)
	if t.Command == "self-update" {
		if err := checkBinary(path); err != nil {
			return false, err
		}
	}
	return t.replace(ctx, path)
}

func (t Target) replace(ctx context.Context, path string) (bool, error) {
	if err := os.Chmod(path, t.Mode); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := os.Rename(path, t.Out); err != nil {
		return false, err
	}
	return true, nil
}

func selfTarget() (Target, error) {
	path, err := os.Executable()
	if err != nil {
		return Target{}, err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return Target{}, err
	}
	return Target{Command: "self-update", Out: path, Mode: 0755, Name: "infrared-" + runtime.GOOS + "-" + runtime.GOARCH}, nil
}
