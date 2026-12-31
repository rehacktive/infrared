package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"infrared/internal/protocol"
	"infrared/internal/secrets"
)

// Take a snapshot of the version names before copying. The final activation
// takes a fresh snapshot after draining publishers. Never resolve "latest".
type releaseMigration struct {
	source, target Repository
}

type versionRef struct{ name, version string }

func (job releaseMigration) versions(ctx context.Context) ([]versionRef, error) {
	var versions []versionRef
	add := func(name, version string) error {
		versions = append(versions, versionRef{name, version})
		return ctx.Err()
	}
	src := job.source.Remote
	if src == nil {
		err := job.source.walkVersions(Filter{FullCatalog: true}, add)
		return versions, err
	}
	pages := s3.NewListObjectsV2Paginator(src.Client, &s3.ListObjectsV2Input{Bucket: src.bucket, Prefix: &src.prefix})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, obj := range page.Contents {
			if name, version, ok := src.releaseKey(aws.ToString(obj.Key)); ok {
				if err := add(name, version); err != nil {
					return nil, err
				}
			}
		}
	}
	return versions, nil
}

func (job releaseMigration) scan(ctx context.Context, versions []versionRef, dry bool, report func(string, string, bool, error)) error {
	for _, ref := range versions {
		if err := ctx.Err(); err != nil {
			return err
		}
		existing, err := job.copyVersion(ctx, ref, dry)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		report(ref.name, ref.version, existing, err)
	}
	return nil
}

// raw is the original release.json, not a reconstruction from the catalog.
type migrationObject struct {
	item     protocol.Release
	raw      []byte
	metadata map[string]string
	body     io.ReadCloser
}

func (src Repository) openVersion(ctx context.Context, id versionRef) (migrationObject, error) {
	if src.Remote == nil {
		return src.openLocalVersion(id)
	}
	s := src.Remote
	kind, err := s.ComponentType(ctx, id.name)
	if err != nil {
		return migrationObject{}, err
	}
	out, err := s.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: s.bucket, Key: s.key(id.name, id.version)})
	if err != nil {
		return migrationObject{}, err
	}
	raw, err := base64.StdEncoding.DecodeString(out.Metadata["infrared"])
	if err != nil {
		out.Body.Close()
		return migrationObject{}, protocol.ErrContentMismatch
	}
	item, err := parseRelease(raw, id.name, id.version)
	if err == nil && aws.ToInt64(out.ContentLength) != item.Size {
		err = protocol.ErrContentMismatch
	}
	if err == nil && kind != item.ComponentType() {
		err = secrets.ErrSecretType
	}
	if err != nil {
		out.Body.Close()
		return migrationObject{}, err
	}
	return migrationObject{item: item, raw: raw, body: out.Body, metadata: out.Metadata}, nil
}

func (s Disk) openLocalVersion(id versionRef) (migrationObject, error) {
	dir := s.Path(id.name, id.version)
	for _, file := range []string{"release.json", "blob"} {
		info, err := os.Lstat(filepath.Join(dir, file))
		if err != nil {
			return migrationObject{}, err
		}
		if !info.Mode().IsRegular() {
			return migrationObject{}, fmt.Errorf("%s deve essere un file regolare", file)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		return migrationObject{}, err
	}
	r, err := parseRelease(raw, id.name, id.version)
	if err != nil {
		return migrationObject{}, err
	}
	if err = checkSecretType(filepath.Dir(dir), r); err != nil && !os.IsNotExist(err) {
		return migrationObject{}, err
	}
	f, err := os.Open(filepath.Join(dir, "blob"))
	if err != nil {
		return migrationObject{}, err
	}
	return migrationObject{item: r, raw: raw, body: f}, nil
}

func (obj migrationObject) reader() (io.Reader, error) {
	if obj.item.Secret {
		return secrets.Reader(obj.body, obj.item.PasswordProtected)
	}
	return obj.body, nil
}

func (job releaseMigration) copyVersion(ctx context.Context, id versionRef, dry bool) (bool, error) {
	obj, err := job.source.openVersion(ctx, id)
	if err != nil {
		return false, err
	}
	defer obj.body.Close()
	body, err := obj.reader()
	if err != nil {
		return false, err
	}
	if job.target.Remote == nil {
		return job.target.restoreLocal(ctx, id, obj, body, dry)
	}
	return job.target.Remote.copyToBucket(ctx, obj, body, dry)
}

var errDiskConflict = errors.New("conflitto sul disco: versione presente con metadati diversi")

func (s Disk) verifyLocal(id versionRef, want migrationObject) error {
	found, err := s.openLocalVersion(id)
	if err != nil {
		return err
	}
	defer found.body.Close()
	if !bytes.Equal(found.raw, want.raw) {
		return errDiskConflict
	}
	return verifyReleaseBody(found.body, want.item)
}

func (s Disk) restoreLocal(ctx context.Context, id versionRef, obj migrationObject, body io.Reader, dry bool) (bool, error) {
	r := obj.item
	dir := s.Path(id.name, id.version)
	component := filepath.Dir(dir)
	// Never follow a component symlink out of the selected data directory.
	if info, err := os.Lstat(component); err == nil {
		if !info.IsDir() {
			return false, errDiskConflict
		}
		if err := checkSecretType(component, r); err != nil && !os.IsNotExist(err) {
			return false, err
		}
	} else if !os.IsNotExist(err) {
		return false, err
	}
	info, err := os.Lstat(dir)
	if err == nil {
		if !info.IsDir() {
			return false, errDiskConflict
		}
		if err = verifyReleaseBody(body, r); err != nil {
			return false, err
		}
		return true, s.verifyLocal(id, obj)
	}
	if !os.IsNotExist(err) {
		return false, err
	}
	if dry {
		return false, verifyReleaseBody(body, r)
	}
	// stageVersion checks size and digest before making the directory visible.
	_, err = s.stageVersion(r, obj.raw, func(w io.Writer) error {
		if _, err := io.Copy(w, body); err != nil {
			return err
		}
		return ctx.Err()
	})
	if err != nil && !errors.Is(err, protocol.ErrPublished) {
		return false, err
	}
	return false, s.verifyLocal(id, obj)
}

func (s *S3Store) copyToBucket(ctx context.Context, obj migrationObject, body io.Reader, dry bool) (bool, error) {
	r := obj.item
	if obj.metadata == nil {
		encoded, err := encodeS3Metadata(obj.raw)
		if err != nil {
			return false, err
		}
		obj.metadata = map[string]string{"infrared": encoded}
	}
	// A corrupt local file fails before any request for this destination version.
	f, local := obj.body.(*os.File)
	verifySource := func() error {
		if local {
			return nil
		}
		return verifyReleaseBody(body, r)
	}
	if local {
		if err := verifyReleaseBody(body, r); err != nil {
			return false, fmt.Errorf("file locale: %w", err)
		}
	}
	kind, err := s.ComponentType(ctx, r.Name)
	if err != nil {
		return false, err
	}
	if kind != "" && kind != r.ComponentType() {
		return false, secrets.ErrSecretType
	}
	err = s.verifyObject(ctx, r, obj.metadata)
	if err == nil {
		if kind == "" {
			return false, errors.New("tipo componente mancante su S3")
		}
		return true, verifySource()
	}
	if !S3Code(err, "NoSuchKey") {
		return false, err
	}
	if dry {
		return false, verifySource()
	}

	// A bucket-to-bucket transfer can use separate credentials and endpoints.
	// Only one missing object needs a private, seekable file for multipart retries.
	if !local {
		f, err = os.CreateTemp("", "infrared-migration-*")
		if err != nil {
			return false, err
		}
		defer os.Remove(f.Name())
		defer f.Close()
		body = io.TeeReader(body, f)
	}
	if err := verifySource(); err != nil {
		return false, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	if err := s.publishWithMetadata(ctx, f, r, obj.metadata); err != nil && !errors.Is(err, protocol.ErrPublished) {
		return false, err
	}
	// A concurrent migration may have won the conditional write.
	return false, s.verifyObject(ctx, r, obj.metadata)
}
