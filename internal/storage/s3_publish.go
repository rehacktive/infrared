package storage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"infrared/internal/protocol"
	"infrared/internal/secrets"
)

var errS3Conflict = errors.New("conflitto S3: versione presente con metadati diversi")

// A permanent marker keeps the component type fixed across publishers and
// deletions. The release itself is one conditional write, metadata included.
func (s *S3Store) Publish(ctx context.Context, src Disk, r protocol.Release) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.Open(filepath.Join(src.Path(r.Name, r.Version), "blob"))
	if err != nil {
		return err
	}
	defer f.Close()
	encoded, err := encodeS3Metadata(data)
	if err != nil {
		return err
	}
	return s.publishBlob(ctx, f, r, encoded)
}

func encodeS3Metadata(data []byte) (string, error) {
	encoded := base64.StdEncoding.EncodeToString(data)
	if len(encoded)+len("infrared") > 2048 {
		return "", fmt.Errorf("metadati troppo grandi per S3")
	}
	return encoded, nil
}

func (s *S3Store) publishBlob(ctx context.Context, f *os.File, r protocol.Release, encoded string) error {
	return s.publishWithMetadata(ctx, f, r, map[string]string{"infrared": encoded})
}

func (s *S3Store) publishWithMetadata(ctx context.Context, f *os.File, r protocol.Release, metadata map[string]string) error {
	_, err := s.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: s.bucket, Key: aws.String(s.prefix + r.Name + "/.infrared-type"),
		Body: strings.NewReader(r.ComponentType()), IfNoneMatch: aws.String("*"),
	})
	if S3Code(err, "PreconditionFailed") {
		kind, readErr := s.ComponentType(ctx, r.Name)
		if readErr != nil {
			return readErr
		}
		if kind != r.ComponentType() {
			return secrets.ErrSecretType
		}
	} else if err != nil {
		return err
	}
	key := s.key(r.Name, r.Version)
	if r.Size <= PartSize {
		_, err = s.Client.PutObject(ctx, &s3.PutObjectInput{
			Bucket: s.bucket, Key: key, Body: f, ContentLength: &r.Size, Metadata: metadata, IfNoneMatch: aws.String("*"),
		})
	} else {
		err = s.multipart(ctx, key, f, r.Size, metadata)
	}
	if S3Code(err, "PreconditionFailed") || S3Code(err, "ConditionalRequestConflict") {
		return fmt.Errorf("%s@%s %w", r.Name, r.Version, protocol.ErrPublished)
	}
	return err
}

const PartSize int64 = 64 << 20

func (s *S3Store) multipart(ctx context.Context, key *string, src io.ReaderAt, size int64, metadata map[string]string) error {
	// S3 accepts up to 10,000 parts. Section readers let the SDK retry a part
	// without buffering an entire image in memory.
	chunk := max(PartSize, (size-1)/10000+1)
	started, err := s.Client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: s.bucket, Key: key, Metadata: metadata})
	if err != nil {
		return err
	}
	id := started.UploadId
	completed := false
	defer func() {
		if completed {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, err := s.Client.AbortMultipartUpload(cleanup, &s3.AbortMultipartUploadInput{Bucket: s.bucket, Key: key, UploadId: id})
		if err != nil {
			log.Printf("annullamento multipart S3: %v", err)
		}
	}()
	var parts []types.CompletedPart
	for start := int64(0); start < size; start += chunk {
		number := int32(len(parts) + 1)
		n := min(chunk, size-start)
		out, err := s.Client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket: s.bucket, Key: key, UploadId: id, PartNumber: &number, Body: io.NewSectionReader(src, start, n), ContentLength: &n,
		})
		if err != nil {
			return err
		}
		parts = append(parts, types.CompletedPart{PartNumber: &number, ETag: out.ETag, ChecksumCRC32: out.ChecksumCRC32})
	}
	_, err = s.Client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: s.bucket, Key: key, UploadId: id, IfNoneMatch: aws.String("*"), MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	completed = err == nil
	return err
}
