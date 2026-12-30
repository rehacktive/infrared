package main

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
)

// Keep request authorization and release validation independent of the backend.
type repository struct {
	store
	remote *s3Store
}

func (s repository) catalogFor(ctx context.Context, g clientGrant) ([]release, error) {
	if s.remote != nil {
		return s.remote.list(ctx, g)
	}
	return s.list(g)
}

func (s repository) upload(ctx context.Context, r release, body io.Reader, verify func(int64) error) (release, error) {
	if s.remote == nil {
		return s.publishFile(r, body, verify)
	}
	// Stage privately until the existing size, digest and age checks have passed.
	dir, err := os.MkdirTemp("", "infrared-s3-")
	if err != nil {
		return r, err
	}
	defer os.RemoveAll(dir)
	tmp := store(dir)
	saved, err := tmp.publishFile(r, body, verify)
	if err != nil {
		return saved, err
	}
	return saved, s.remote.publish(ctx, tmp, saved)
}

func (s repository) lookupRelease(ctx context.Context, name, version string) (release, error) {
	if s.remote != nil {
		return s.remote.metadata(ctx, name, version)
	}
	dir := s.path(name, version)
	for _, path := range []string{filepath.Dir(dir), dir, filepath.Join(dir, "release.json"), filepath.Join(dir, "blob")} {
		fi, err := os.Lstat(path)
		if err != nil {
			return release{}, err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return release{}, os.ErrNotExist
		}
	}
	return s.metadata(name, version)
}

func (s repository) available(ctx context.Context, item release) bool {
	if s.remote != nil {
		current, err := s.remote.metadata(ctx, item.Name, item.Version)
		return err == nil && current == item
	}
	info, err := os.Lstat(filepath.Join(s.path(item.Name, item.Version), "blob"))
	return err == nil && info.Mode().IsRegular() && info.Size() == item.Size
}

func (s repository) serveBlob(w http.ResponseWriter, req *http.Request, item release) {
	if s.remote != nil {
		s.remote.download(w, req, item)
		return
	}
	f, err := os.Open(filepath.Join(s.path(item.Name, item.Version), "blob"))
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

func (s repository) deleteRelease(ctx context.Context, item release) error {
	if s.remote != nil {
		return s.remote.remove(ctx, item)
	}
	return s.removeRelease(item)
}

func (s repository) checkAutomatic(ctx context.Context, name string) error {
	if !validName.MatchString(name) {
		return nil
	}
	if s.remote != nil {
		kind, err := s.remote.componentType(ctx, name)
		if err != nil {
			return err
		}
		if kind == "secret-password" {
			return errManualSecret
		}
	} else if s.manualOnly(name) {
		return errManualSecret
	}
	return nil
}

// Never expose storage provider diagnostics or confuse an outage with a missing release.
func storageFailure(w http.ResponseWriter, err error) bool {
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errManualSecret) {
		return false
	}
	log.Print(err)
	http.Error(w, "Archivio non disponibile.", http.StatusServiceUnavailable)
	return true
}
