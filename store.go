package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	errPublished       = errors.New("già pubblicata")
	errContentMismatch = errors.New("dimensione o SHA-256 diversi da quelli dichiarati")
	validName          = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	validVersion       = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	validDigest        = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type release struct {
	Name              string `json:"name"`
	Version           string `json:"version"`
	Size              int64  `json:"size"`
	SHA256            string `json:"sha256"`
	Image             string `json:"image,omitempty"`
	ImageID           string `json:"image_id,omitempty"`
	Secret            bool   `json:"secret,omitempty"`
	PasswordProtected bool   `json:"password_protected,omitempty"`
}

func (r release) validate() error {
	if r.PasswordProtected && !r.Secret {
		return errInvalidSecret
	}
	if !validName.MatchString(r.Name) || !validVersion.MatchString(r.Version) {
		return errors.New("nome o versione non validi, usa nome@1.2.3")
	}
	if r.Size <= 0 || !validDigest.MatchString(r.SHA256) {
		return errors.New("dimensione o SHA-256 non validi")
	}
	if r.Image != "" {
		if r.Secret {
			return errInvalidSecret
		}
		if !taggedImage(r.Image) || !validDigest.MatchString(strings.TrimPrefix(r.ImageID, "sha256:")) || !strings.HasPrefix(r.ImageID, "sha256:") {
			return errors.New("immagine o ID Docker non valido")
		}
	} else if r.ImageID != "" {
		return errors.New("ID Docker senza immagine")
	}
	return nil
}

func compareVersions(a, b string) int {
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for i := range left {
		x, _ := strconv.Atoi(left[i])
		y, _ := strconv.Atoi(right[i])
		if x != y {
			return x - y
		}
	}
	return 0
}

type store string

func (s store) path(name, version string) string {
	return filepath.Join(string(s), name, version)
}

// Writers such as docker save produce ordinary artifacts. Secrets require a
// pre-encrypted source reader, checked by publishFile before any staging.
func (s store) publish(r release, write func(io.Writer) error) (release, error) {
	if r.Secret {
		return r, errInvalidSecret
	}
	return s.stageRelease(r, write)
}

// The server sees a release only after both files are complete. A second
// publisher cannot rename a directory over an existing non-empty release.
func (s store) stageRelease(r release, write func(io.Writer) error) (release, error) {
	if !validName.MatchString(r.Name) || !validVersion.MatchString(r.Version) {
		return r, errors.New("nome o versione non validi, usa nome@1.2.3")
	}
	dest := s.path(r.Name, r.Version)
	if err := os.MkdirAll(filepath.Dir(dest), 0750); err != nil {
		return r, err
	}
	if err := checkSecretType(filepath.Dir(dest), r); err != nil && !os.IsNotExist(err) {
		return r, err
	}
	if _, err := os.Stat(dest); err == nil {
		return r, fmt.Errorf("%s@%s %w", r.Name, r.Version, errPublished)
	} else if !os.IsNotExist(err) {
		return r, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".publish-")
	if err != nil {
		return r, err
	}
	defer os.RemoveAll(stage)
	f, err := os.OpenFile(filepath.Join(stage, "blob"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return r, err
	}
	hash := sha256.New()
	err = write(io.MultiWriter(f, hash))
	closeErr := f.Close()
	if err != nil {
		return r, err
	}
	if closeErr != nil {
		return r, closeErr
	}
	info, err := os.Stat(filepath.Join(stage, "blob"))
	if err != nil {
		return r, err
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if r.SHA256 != "" && (r.Size != info.Size() || r.SHA256 != digest) {
		return r, errContentMismatch
	}
	r.Size = info.Size()
	r.SHA256 = digest
	if err := r.validate(); err != nil {
		return r, err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return r, err
	}
	if err := os.WriteFile(filepath.Join(stage, "release.json"), data, 0640); err != nil {
		return r, err
	}
	if err := lockSecretType(filepath.Dir(dest), stage, r); err != nil {
		return r, err
	}
	if err := os.Rename(stage, dest); err != nil {
		if _, statErr := os.Stat(dest); statErr == nil {
			return r, fmt.Errorf("%s@%s %w", r.Name, r.Version, errPublished)
		}
		return r, err
	}
	return r, nil
}

func (s store) metadata(name, version string) (release, error) {
	data, err := os.ReadFile(filepath.Join(s.path(name, version), "release.json"))
	if err != nil {
		return release{}, err
	}
	var r release
	if json.Unmarshal(data, &r) != nil || r.validate() != nil || r.Name != name || r.Version != version {
		return release{}, fmt.Errorf("metadati non validi per %s@%s", name, version)
	}
	return r, nil
}

func (s store) list(g clientGrant) ([]release, error) {
	names, err := os.ReadDir(string(s))
	if err != nil {
		return nil, err
	}
	releases := []release{}
	for _, name := range names {
		if !name.IsDir() || !validName.MatchString(name.Name()) || !g.allows(name.Name()) {
			continue
		}
		dir := filepath.Join(string(s), name.Name())
		versions, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, v := range versions {
			if !v.IsDir() || !validVersion.MatchString(v.Name()) {
				continue
			}
			r, err := s.metadata(name.Name(), v.Name())
			// A deletion may have retired this version since ReadDir.
			if os.IsNotExist(err) {
				if _, statErr := os.Lstat(s.path(name.Name(), v.Name())); os.IsNotExist(statErr) {
					continue
				}
			}
			if err != nil {
				return nil, err
			}
			releases = append(releases, r)
		}
	}
	sortReleases(releases)
	return releases, nil
}

func sortReleases(releases []release) {
	slices.SortFunc(releases, func(a, b release) int {
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		return compareVersions(b.Version, a.Version)
	})
}
