package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
)

// A permanent marker keeps the component type fixed across publishers and
// deletions. The release itself is one conditional write, metadata included.
func (s *s3Store) publish(ctx context.Context, src store, r release) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	metadata := map[string]string{"infrared": base64.StdEncoding.EncodeToString(data)}
	if len(metadata["infrared"])+len("infrared") > 2048 {
		return fmt.Errorf("metadati troppo grandi per S3")
	}
	f, err := os.Open(filepath.Join(src.path(r.Name, r.Version), "blob"))
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: s.bucket, Key: aws.String(s.prefix + r.Name + "/.infrared-type"),
		Body: strings.NewReader(r.componentType()), IfNoneMatch: aws.String("*"),
	})
	if s3Code(err, "PreconditionFailed") {
		kind, readErr := s.componentType(ctx, r.Name)
		if readErr != nil {
			return readErr
		}
		if kind != r.componentType() {
			return errSecretType
		}
	} else if err != nil {
		return err
	}
	key := s.key(r.Name, r.Version)
	if r.Size <= partSize {
		_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
			Bucket: s.bucket, Key: key, Body: f, ContentLength: &r.Size, Metadata: metadata, IfNoneMatch: aws.String("*"),
		})
	} else {
		err = s.multipart(ctx, key, f, r.Size, metadata)
	}
	if s3Code(err, "PreconditionFailed") || s3Code(err, "ConditionalRequestConflict") {
		return fmt.Errorf("%s@%s %w", r.Name, r.Version, errPublished)
	}
	return err
}

const partSize int64 = 64 << 20

func (s *s3Store) multipart(ctx context.Context, key *string, src io.ReaderAt, size int64, metadata map[string]string) error {
	// S3 accepts up to 10,000 parts. Section readers let the SDK retry a part
	// without buffering an entire image in memory.
	chunk := max(partSize, (size-1)/10000+1)
	started, err := s.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: s.bucket, Key: key, Metadata: metadata})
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
		_, err := s.client.AbortMultipartUpload(cleanup, &s3.AbortMultipartUploadInput{Bucket: s.bucket, Key: key, UploadId: id})
		if err != nil {
			log.Printf("annullamento multipart S3: %v", err)
		}
	}()
	var parts []types.CompletedPart
	for start := int64(0); start < size; start += chunk {
		number := int32(len(parts) + 1)
		n := min(chunk, size-start)
		out, err := s.client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket: s.bucket, Key: key, UploadId: id, PartNumber: &number, Body: io.NewSectionReader(src, start, n), ContentLength: &n,
		})
		if err != nil {
			return err
		}
		parts = append(parts, types.CompletedPart{PartNumber: &number, ETag: out.ETag, ChecksumCRC32: out.ChecksumCRC32})
	}
	_, err = s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: s.bucket, Key: key, UploadId: id, IfNoneMatch: aws.String("*"), MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	completed = err == nil
	return err
}
