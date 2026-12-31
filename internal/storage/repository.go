package storage

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"infrared/internal/protocol"
	"infrared/internal/secrets"
)

// Keep request authorization and release validation independent of the backend.
type Repository struct {
	Disk
	Remote *S3Store
}

func (s Repository) CatalogFor(ctx context.Context, g Filter) ([]protocol.Release, error) {
	if s.Remote != nil {
		return s.Remote.List(ctx, g)
	}
	return s.List(g)
}

func (s Repository) Upload(ctx context.Context, r protocol.Release, body io.Reader, verify func(int64) error) (protocol.Release, error) {
	if s.Remote == nil {
		return s.PublishFile(r, body, verify)
	}
	// Stage privately until the existing size, digest and age checks have passed.
	dir, err := os.MkdirTemp("", "infrared-s3-")
	if err != nil {
		return r, err
	}
	defer os.RemoveAll(dir)
	tmp := Disk(dir)
	saved, err := tmp.PublishFile(r, body, verify)
	if err != nil {
		return saved, err
	}
	return saved, s.Remote.Publish(ctx, tmp, saved)
}

func (s Repository) LookupRelease(ctx context.Context, name, version string) (protocol.Release, error) {
	if s.Remote != nil {
		return s.Remote.Metadata(ctx, name, version)
	}
	dir := s.Path(name, version)
	for _, path := range []string{filepath.Dir(dir), dir, filepath.Join(dir, "release.json"), filepath.Join(dir, "blob")} {
		fi, err := os.Lstat(path)
		if err != nil {
			return protocol.Release{}, err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return protocol.Release{}, os.ErrNotExist
		}
	}
	return s.Metadata(name, version)
}

func (s Repository) Available(ctx context.Context, item protocol.Release) bool {
	if s.Remote != nil {
		current, err := s.Remote.Metadata(ctx, item.Name, item.Version)
		return err == nil && current == item
	}
	info, err := os.Lstat(filepath.Join(s.Path(item.Name, item.Version), "blob"))
	return err == nil && info.Mode().IsRegular() && info.Size() == item.Size
}

func (s Repository) ServeBlob(w http.ResponseWriter, req *http.Request, item protocol.Release) {
	if s.Remote != nil {
		s.Remote.download(w, req, item)
		return
	}
	f, err := os.Open(filepath.Join(s.Path(item.Name, item.Version), "blob"))
	if err != nil {
		http.NotFound(w, req)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != item.Size {
		http.Error(w, "File non disponibile.", http.StatusConflict)
		return
	}
	http.ServeContent(w, req, "blob", info.ModTime(), f)
}

func (s Repository) DeleteRelease(ctx context.Context, item protocol.Release) error {
	if s.Remote != nil {
		return s.Remote.remove(ctx, item)
	}
	return s.RemoveRelease(item)
}

func (s Repository) CheckAutomatic(ctx context.Context, name string) error {
	if !protocol.ValidName.MatchString(name) {
		return nil
	}
	if s.Remote != nil {
		kind, err := s.Remote.ComponentType(ctx, name)
		if err != nil {
			return err
		}
		if kind == "secret-password" {
			return secrets.ErrManualSecret
		}
	} else if s.manualOnly(name) {
		return secrets.ErrManualSecret
	}
	return nil
}

// Never expose storage provider diagnostics or confuse an outage with a missing release.
func HandleError(w http.ResponseWriter, err error) bool {
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, secrets.ErrManualSecret) {
		return false
	}
	log.Print(err)
	http.Error(w, "Archivio non disponibile.", http.StatusServiceUnavailable)
	return true
}
