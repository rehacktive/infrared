package storage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"golang.org/x/sync/errgroup"

	"infrared/internal/protocol"
)

type S3Options struct {
	auth      savedS3Credentials
	Bucket    string `json:"bucket"`
	Region    string `json:"region"`
	Prefix    string `json:"prefix"`
	Endpoint  string `json:"endpoint"`
	PathStyle bool   `json:"path_style"`
}

func (o *S3Options) Flags(f *flag.FlagSet) {
	f.StringVar(&o.Bucket, "s3-bucket", "", "bucket S3 delle release")
	f.StringVar(&o.Prefix, "s3-prefix", "", "prefisso nel bucket S3")
	f.StringVar(&o.Region, "s3-region", "", "regione S3 (default: configurazione AWS)")
	f.StringVar(&o.Endpoint, "s3-endpoint", "", "endpoint di un servizio compatibile con S3")
	f.BoolVar(&o.PathStyle, "s3-path-style", false, "usa URL S3 con il bucket nel percorso")
}

type S3Store struct {
	Options S3Options
	Client  *s3.Client
	bucket  *string
	prefix  string
	// Agents poll the catalog frequently. Reuse HEAD metadata only while
	// LIST still reports the same object. Downloads always verify the object.
	mu      sync.Mutex
	catalog map[string]cachedRelease
}

type cachedRelease struct {
	protocol.Release
	etag     string
	modified time.Time
}

func (o S3Options) validate() error {
	if !protocol.ValidName.MatchString(o.Bucket) {
		return errors.New("specifica un -s3-bucket valido")
	}
	prefix := strings.Trim(o.Prefix, "/")
	if prefix != "" {
		for _, part := range strings.Split(prefix, "/") {
			if !protocol.ValidName.MatchString(part) {
				return errors.New("prefisso S3 non valido")
			}
		}
	}
	if o.Endpoint != "" {
		u, err := url.Parse(o.Endpoint)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
			(u.Scheme != "https" && !(u.Scheme == "http" && protocol.Loopback(u.Hostname()))) {
			return errors.New("-s3-endpoint richiede HTTPS o HTTP su localhost")
		}
	}
	return nil
}

func (o S3Options) Open(ctx context.Context) (*S3Store, error) {
	if o == (S3Options{}) {
		return nil, nil
	}
	if err := o.validate(); err != nil {
		return nil, err
	}
	prefix := strings.Trim(o.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	options := []func(*config.LoadOptions) error{config.WithRegion(o.Region)}
	if o.auth.box != "" {
		// A missing sidecar must not prevent the console from starting: the
		// administrator can supply replacement keys there. Never fall back to IAM.
		provider := aws.NewCredentialsCache(aws.CredentialsProviderFunc(o.loadCredentials))
		options = append(options, config.WithCredentialsProvider(provider))
	}
	cfg, err := config.LoadDefaultConfig(ctx, options...)
	if err != nil {
		return nil, err
	}
	if cfg.Region == "" {
		return nil, errors.New("imposta -s3-region oppure AWS_REGION")
	}
	client := s3.NewFromConfig(cfg, func(opt *s3.Options) {
		opt.UsePathStyle = o.PathStyle
		if o.Endpoint != "" {
			opt.BaseEndpoint = aws.String(strings.TrimRight(o.Endpoint, "/"))
		}
	})
	return &S3Store{Options: o, Client: client, bucket: &o.Bucket, prefix: prefix, catalog: make(map[string]cachedRelease)}, nil
}

func S3Code(err error, code string) bool {
	var api smithy.APIError
	return errors.As(err, &api) && api.ErrorCode() == code
}

func (s *S3Store) key(name, version string) *string {
	return aws.String(s.prefix + name + "/" + version + "/blob")
}

func (s *S3Store) ComponentType(ctx context.Context, name string) (string, error) {
	if !protocol.ValidName.MatchString(name) {
		return "", errors.New("nome componente non valido")
	}
	out, err := s.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: s.bucket, Key: aws.String(s.prefix + name + "/.infrared-type")})
	if S3Code(err, "NoSuchKey") {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer out.Body.Close()
	data, err := io.ReadAll(io.LimitReader(out.Body, 32))
	if err != nil {
		return "", err
	}
	switch string(data) {
	case "file", "secret", "secret-password":
		return string(data), nil
	default:
		return "", errors.New("tipo componente S3 non valido")
	}
}

func decodeS3Release(meta map[string]string, name, version string, size int64) (protocol.Release, error) {
	var r protocol.Release
	data, err := base64.StdEncoding.DecodeString(meta["infrared"])
	if err != nil || json.Unmarshal(data, &r) != nil || r.Validate() != nil || r.Name != name || r.Version != version || r.Size != size {
		return protocol.Release{}, fmt.Errorf("metadati S3 non validi per %s@%s", name, version)
	}
	return r, nil
}

func (s *S3Store) head(ctx context.Context, name, version string) (protocol.Release, *string, error) {
	out, err := s.Client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: s.bucket, Key: s.key(name, version)})
	if S3Code(err, "NotFound") || S3Code(err, "NoSuchKey") {
		return protocol.Release{}, nil, os.ErrNotExist
	}
	if err != nil {
		return protocol.Release{}, nil, err
	}
	if aws.ToString(out.ETag) == "" {
		return protocol.Release{}, nil, errors.New("ETag S3 mancante")
	}
	item, err := decodeS3Release(out.Metadata, name, version, aws.ToInt64(out.ContentLength))
	return item, out.ETag, err
}

func (s *S3Store) Metadata(ctx context.Context, name, version string) (protocol.Release, error) {
	item, _, err := s.head(ctx, name, version)
	return item, err
}

func (s *S3Store) listedRelease(ctx context.Context, name, version, etag string, modified time.Time, size int64) (protocol.Release, error) {
	// ETags can match for identical bytes with different metadata. Don't cache
	// until the one-second LastModified timestamp has advanced past this write.
	if etag == "" || modified.IsZero() || time.Since(modified) < 2*time.Second {
		return s.Metadata(ctx, name, version)
	}
	key := name + "/" + version
	s.mu.Lock()
	cached, ok := s.catalog[key]
	s.mu.Unlock()
	if ok && cached.etag == etag && cached.modified.Equal(modified) && cached.Size == size {
		return cached.Release, nil
	}
	r, current, err := s.head(ctx, name, version)
	if err == nil && aws.ToString(current) == etag && r.Size == size {
		s.mu.Lock()
		if len(s.catalog) >= 10000 {
			clear(s.catalog)
		}
		s.catalog[key] = cachedRelease{Release: r, etag: etag, modified: modified}
		s.mu.Unlock()
	}
	return r, err
}

func (s *S3Store) releaseKey(object string) (string, string, bool) {
	key, ok := strings.CutPrefix(object, s.prefix)
	name, rest, _ := strings.Cut(key, "/")
	version, file, _ := strings.Cut(rest, "/")
	return name, version, ok && file == "blob" && protocol.ValidName.MatchString(name) && protocol.ValidVersion.MatchString(version)
}

func (s *S3Store) List(ctx context.Context, g Filter) ([]protocol.Release, error) {
	results := []protocol.Release{}
	pages := s3.NewListObjectsV2Paginator(s.Client, &s3.ListObjectsV2Input{Bucket: s.bucket, Prefix: &s.prefix})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		var mu sync.Mutex
		group, partCtx := errgroup.WithContext(ctx)
		group.SetLimit(8)
		for _, obj := range page.Contents {
			name, version, ok := s.releaseKey(aws.ToString(obj.Key))
			if !ok || !g.Allows(name) {
				continue
			}
			group.Go(func() error {
				item, err := s.listedRelease(partCtx, name, version, aws.ToString(obj.ETag), aws.ToTime(obj.LastModified), aws.ToInt64(obj.Size))
				if errors.Is(err, os.ErrNotExist) { // Deleted since listing.
					return nil
				}
				if err != nil {
					return err
				}
				mu.Lock()
				results = append(results, item)
				mu.Unlock()
				return nil
			})
		}
		if err := group.Wait(); err != nil {
			return nil, err
		}
	}
	sortReleases(results)
	return results, nil
}

func (s *S3Store) download(w http.ResponseWriter, req *http.Request, item protocol.Release) {
	input := &s3.GetObjectInput{Bucket: s.bucket, Key: s.key(item.Name, item.Version)}
	if value := req.Header.Get("Range"); value != "" && req.Header.Get("If-Range") == "" && !strings.Contains(value, ",") {
		input.Range = aws.String(value)
	}
	out, err := s.Client.GetObject(req.Context(), input)
	if err != nil {
		w.Header().Del("Content-Disposition")
		switch {
		case S3Code(err, "NoSuchKey"):
			http.NotFound(w, req)
		case S3Code(err, "InvalidRange"):
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", item.Size))
			http.Error(w, "Intervallo non valido.", http.StatusRequestedRangeNotSatisfiable)
		default:
			HandleError(w, err)
		}
		return
	}
	defer out.Body.Close()
	// A delete and republish may have raced the metadata lookup.
	actual, err := decodeS3Release(out.Metadata, item.Name, item.Version, item.Size)
	if err != nil || actual != item || out.ContentLength == nil || (out.ContentRange == nil && *out.ContentLength != item.Size) {
		w.Header().Del("Content-Disposition")
		http.Error(w, "Release cambiata. Ricarica il catalogo.", http.StatusConflict)
		return
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", fmt.Sprint(*out.ContentLength))
	if out.ContentRange != nil {
		w.Header().Set("Content-Range", *out.ContentRange)
		w.WriteHeader(http.StatusPartialContent)
	}
	if req.Method != http.MethodHead {
		if _, err := io.Copy(w, out.Body); err != nil {
			log.Printf("download S3 %s@%s: %v", item.Name, item.Version, err)
		}
	}
}

func (s *S3Store) remove(ctx context.Context, item protocol.Release) error {
	current, etag, err := s.head(ctx, item.Name, item.Version)
	if err != nil {
		return err
	}
	if current != item {
		return errors.New("release S3 cambiata")
	}
	_, err = s.Client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: s.bucket, Key: s.key(item.Name, item.Version), IfMatch: etag})
	return err
}
