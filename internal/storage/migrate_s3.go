package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"infrared/internal/protocol"
)

// A migration is a copy. No database or checkpoint is required: the objects
// themselves record progress, and a rerun verifies them before skipping.
func (s *S3Store) Migrate(ctx context.Context, src Disk, dry bool, out io.Writer) error {
	var copied, skipped, failed int
	job := releaseMigration{source: Repository{Disk: src}, target: Repository{Remote: s}}
	versions, err := job.versions(ctx)
	if err != nil {
		return err
	}
	err = job.scan(ctx, versions, dry, func(name, version string, existing bool, err error) {
		var status string
		switch {
		case err != nil:
			failed++
			status = "errore: " + err.Error()
		case existing:
			skipped++
			status = "già presente, verificata"
		case dry:
			copied++
			status = "da copiare"
		default:
			copied++
			status = "copiata e verificata"
		}
		fmt.Fprintf(out, "%s@%s  %s\n", name, version, status)
	})
	if ctx.Err() != nil {
		return errors.New("migrazione interrotta, riesegui il comando per riprendere")
	}
	if err != nil {
		return err
	}
	label := "copiate"
	if dry {
		label = "da copiare"
	}
	fmt.Fprintf(out, "Totale %d, %s %d, già presenti %d, errori %d\n", copied+skipped+failed, label, copied, skipped, failed)
	if failed > 0 {
		return fmt.Errorf("migrazione S3 incompleta: %d release con errori", failed)
	}
	return nil
}

func verifyReleaseBody(body io.Reader, r protocol.Release) error {
	hash := sha256.New()
	size, err := io.Copy(hash, body)
	if err != nil {
		return err
	}
	if size != r.Size || hex.EncodeToString(hash.Sum(nil)) != r.SHA256 {
		return protocol.ErrContentMismatch
	}
	return nil
}

func (s *S3Store) verifyObject(ctx context.Context, r protocol.Release, metadata map[string]string) error {
	result, err := s.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: s.bucket, Key: s.key(r.Name, r.Version)})
	if err != nil {
		return err
	}
	defer result.Body.Close()
	if result.ContentLength == nil || *result.ContentLength != r.Size || !maps.Equal(result.Metadata, metadata) {
		return errS3Conflict
	}
	if err := verifyReleaseBody(result.Body, r); err != nil {
		return fmt.Errorf("verifica contenuto S3: %w", err)
	}
	return nil
}
