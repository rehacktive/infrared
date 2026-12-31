package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"filippo.io/age"

	"infrared/internal/protocol"
	"infrared/internal/secrets"
)

// Retire the version with one rename. Delete only the two known files, never
// recursively remove the component directory or follow a publisher's symlink.
func (s Disk) RemoveRelease(r protocol.Release) error {
	dir := s.Path(r.Name, r.Version)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != 2 || entries[0].Name() != "blob" || entries[1].Name() != "release.json" || !entries[0].Type().IsRegular() || !entries[1].Type().IsRegular() {
		return fmt.Errorf("contenuto inatteso in %s", dir)
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".delete-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	hidden := filepath.Join(tmp, "release")
	if err := os.Rename(dir, hidden); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(hidden, "blob")); err != nil {
		return errors.Join(err, os.Rename(hidden, dir))
	}
	if err := os.Remove(filepath.Join(hidden, "release.json")); err != nil {
		return err
	}
	return os.Remove(hidden)
}

type Disk string

func (s Disk) Path(name, version string) string {
	return filepath.Join(string(s), name, version)
}

// Writers such as docker save produce ordinary artifacts. Secrets require a
// pre-encrypted source reader, checked by publishFile before any staging.
func (s Disk) Publish(r protocol.Release, write func(io.Writer) error) (protocol.Release, error) {
	if r.Secret {
		return r, secrets.ErrInvalidSecret
	}
	return s.stageRelease(r, write)
}

// The server sees a release only after both files are complete. A second
// publisher cannot rename a directory over an existing non-empty release.
func (s Disk) stageRelease(r protocol.Release, write func(io.Writer) error) (protocol.Release, error) {
	return s.stageVersion(r, nil, write)
}

// Imported versions retain their original release.json, including unknown
// fields. Validate both the manifest and the staged bytes before the rename.
func (s Disk) stageVersion(r protocol.Release, data []byte, write func(io.Writer) error) (protocol.Release, error) {
	if !protocol.ValidName.MatchString(r.Name) || !protocol.ValidVersion.MatchString(r.Version) {
		return r, errors.New("nome o versione non validi, usa nome@1.2.3")
	}
	dest := s.Path(r.Name, r.Version)
	if err := os.MkdirAll(filepath.Dir(dest), 0750); err != nil {
		return r, err
	}
	if err := checkSecretType(filepath.Dir(dest), r); err != nil && !os.IsNotExist(err) {
		return r, err
	}
	if _, err := os.Stat(dest); err == nil {
		return r, fmt.Errorf("%s@%s %w", r.Name, r.Version, protocol.ErrPublished)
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
		return r, protocol.ErrContentMismatch
	}
	r.Size = info.Size()
	r.SHA256 = digest
	if err := r.Validate(); err != nil {
		return r, err
	}
	if data == nil {
		data, err = json.Marshal(r)
		if err != nil {
			return r, err
		}
	} else if original, err := parseRelease(data, r.Name, r.Version); err != nil || original != r {
		return r, protocol.ErrContentMismatch
	}
	if err := os.WriteFile(filepath.Join(stage, "release.json"), data, 0640); err != nil {
		return r, err
	}
	if err := LockSecretType(filepath.Dir(dest), stage, r); err != nil {
		return r, err
	}
	if err := os.Rename(stage, dest); err != nil {
		if _, statErr := os.Stat(dest); statErr == nil {
			return r, fmt.Errorf("%s@%s %w", r.Name, r.Version, protocol.ErrPublished)
		}
		return r, err
	}
	return r, nil
}

func (s Disk) Metadata(name, version string) (protocol.Release, error) {
	data, err := os.ReadFile(filepath.Join(s.Path(name, version), "release.json"))
	if err != nil {
		return protocol.Release{}, err
	}
	return parseRelease(data, name, version)
}

func parseRelease(data []byte, name, version string) (protocol.Release, error) {
	var r protocol.Release
	if json.Unmarshal(data, &r) != nil || r.Validate() != nil || r.Name != name || r.Version != version {
		return protocol.Release{}, fmt.Errorf("metadati non validi per %s@%s", name, version)
	}
	return r, nil
}

func (s Disk) List(g Filter) ([]protocol.Release, error) {
	releases := []protocol.Release{}
	err := s.walkVersions(g, func(name, version string) error {
		r, err := s.Metadata(name, version)
		// A deletion may have retired this version since ReadDir.
		if os.IsNotExist(err) {
			if _, statErr := os.Lstat(s.Path(name, version)); os.IsNotExist(statErr) {
				return nil
			}
		}
		if err == nil {
			releases = append(releases, r)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	sortReleases(releases)
	return releases, nil
}

func (s Disk) walkVersions(g Filter, visit func(name, version string) error) error {
	names, err := os.ReadDir(string(s))
	if err != nil {
		return err
	}

	for _, name := range names {
		if !name.IsDir() || !protocol.ValidName.MatchString(name.Name()) || !g.Allows(name.Name()) {
			continue
		}
		dir := filepath.Join(string(s), name.Name())
		versions, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, v := range versions {
			if !v.IsDir() || !protocol.ValidVersion.MatchString(v.Name()) {
				continue
			}
			if err := visit(name.Name(), v.Name()); err != nil {
				return err
			}
		}
	}
	return nil
}

func sortReleases(releases []protocol.Release) {
	slices.SortFunc(releases, func(a, b protocol.Release) int {
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		return protocol.CompareVersions(b.Version, a.Version)
	})
}

func (s Disk) PublishPassword(r protocol.Release, src io.Reader, pass string) (protocol.Release, error) {
	recipient, err := age.NewScryptRecipient(pass)
	if err != nil {
		return r, err
	}
	// Match the browser's age scrypt work factor.
	recipient.SetWorkFactor(18)
	encrypted, err := age.EncryptReader(src, recipient)
	if err != nil {
		return r, err
	}
	r.Secret, r.PasswordProtected = true, true
	return s.PublishFile(r, encrypted, nil)
}
