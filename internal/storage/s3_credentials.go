package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"filippo.io/age"
	"github.com/aws/aws-sdk-go-v2/aws"

	"infrared/internal/protocol"
	"infrared/internal/secrets"
)

// Only the ciphertext is stored in SQLite. Resolve the sidecar relative to
// the database opened by this process, including custom -db and CLI paths.
type savedS3Credentials struct {
	box  string
	path string
}

type protectedKeys struct {
	Endpoint    string
	Credentials CredentialInput
}

type CredentialInput struct {
	Mode            string `json:"mode"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	SessionToken    string `json:"session_token"`
}

var errS3Key = errors.New("Chiave locale delle credenziali S3 non disponibile. Controlla il file .s3.key e i permessi.")

func s3KeyPath(ctx context.Context, db *sql.DB) (string, error) {
	var path string
	if err := db.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil || path == "" {
		return "", errS3Key
	}
	return path + ".s3.key", nil
}

func s3Identity(path string) (*age.X25519Identity, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || (info.Mode().Perm() != 0600 && info.Mode().Perm() != 0400) || info.Size() > 1024 {
		return nil, errS3Key
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, errS3Key
	}
	defer clear(raw)
	id, err := age.ParseX25519Identity(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, errS3Key
	}
	return id, nil
}

func (o *S3Options) configureCredentials(ctx context.Context, db *sql.DB, prev S3Options, in CredentialInput) error {
	in.AccessKeyID = strings.TrimSpace(in.AccessKeyID)
	in.SecretAccessKey = strings.TrimSpace(in.SecretAccessKey)
	in.SessionToken = strings.TrimSpace(in.SessionToken)
	if in.Mode != "keys" && (in.AccessKeyID != "" || in.SecretAccessKey != "" || in.SessionToken != "") {
		return errors.New("Scegli di inserire nuove chiavi S3.")
	}
	switch in.Mode {
	case "server":
		return nil
	case "", "saved":
		// Older API clients may omit the credential mode on a normal edit.
		if prev.auth.box == "" && in.Mode == "" {
			return nil
		}
		if prev.auth.box == "" || o.Endpoint != prev.Endpoint {
			return errors.New("Per questo endpoint inserisci di nuovo le chiavi S3.")
		}
		o.auth = prev.auth
		return nil
	case "keys":
		if in.AccessKeyID == "" || in.SecretAccessKey == "" || strings.ContainsAny(in.AccessKeyID+in.SecretAccessKey+in.SessionToken, " \r\n\t") {
			return errors.New("Inserisci Access Key ID e Secret Access Key validi.")
		}
	default:
		return errors.New("Metodo di autenticazione S3 non valido.")
	}
	path, err := s3KeyPath(ctx, db)
	if err != nil {
		return err
	}
	if err = secrets.EnsureIdentity(path); err != nil {
		return errS3Key
	}
	identity, err := s3Identity(path)
	if err != nil {
		return err
	}
	// Bind the keys to the provider that received the administrator's approval.
	var ciphertext bytes.Buffer
	writer, err := age.Encrypt(&ciphertext, identity.Recipient())
	if err != nil {
		return errS3Key
	}
	if err = json.NewEncoder(writer).Encode(protectedKeys{o.Endpoint, in}); err != nil {
		return errS3Key
	}
	if err = writer.Close(); err != nil {
		return errS3Key
	}
	o.auth = savedS3Credentials{box: base64.StdEncoding.EncodeToString(ciphertext.Bytes()), path: path}
	return nil
}

func (o S3Options) loadCredentials(ctx context.Context) (aws.Credentials, error) {
	if err := ctx.Err(); err != nil {
		return aws.Credentials{}, err
	}
	identity, err := s3Identity(o.auth.path)
	if err != nil {
		return aws.Credentials{}, err
	}
	data, err := base64.StdEncoding.DecodeString(o.auth.box)
	if err != nil {
		return aws.Credentials{}, errS3Key
	}
	reader, err := age.Decrypt(bytes.NewReader(data), identity)
	if err != nil {
		return aws.Credentials{}, errS3Key
	}
	var stored protectedKeys
	if err := protocol.DecodeJSON(io.LimitReader(reader, 32768), &stored); err != nil || stored.Endpoint != o.Endpoint {
		return aws.Credentials{}, errS3Key
	}
	c := stored.Credentials
	if c.Mode != "keys" || c.AccessKeyID == "" || c.SecretAccessKey == "" {
		return aws.Credentials{}, errS3Key
	}
	return aws.Credentials{AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretAccessKey, SessionToken: c.SessionToken, Source: "Infrared"}, nil
}
