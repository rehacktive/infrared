package secrets

import (
	"bytes"
	"errors"
	"io"

	"filippo.io/age"
)

var (
	ErrManualSecret  = errors.New("Secret con password riservato al download manuale")
	ErrInvalidSecret = errors.New("Secret non valido. Cifra il file con age in formato binario prima del caricamento.")
	ErrSecretType    = errors.New("Tipo incompatibile. Usa un nome distinto per i Secret e mantieni il tipo per tutte le versioni.")
)

// Inspect the binary age envelope before staging any bytes. Only the recipient
// can authenticate the header and payload. Replay any read-ahead byte for byte.
func Reader(src io.Reader, password bool) (io.Reader, error) {
	var prefix bytes.Buffer
	const maxHeader = 1 << 20
	reader := io.TeeReader(io.LimitReader(src, maxHeader+32), &prefix)
	header, err := age.ExtractHeader(reader)
	if err != nil || len(header) > maxHeader || !bytes.HasPrefix(header, []byte("age-encryption.org/v1\n-> ")) {
		return nil, ErrInvalidSecret
	}
	// age requires the scrypt recipient to be the only stanza in password mode.
	count := bytes.Count(header, []byte("\n-> scrypt "))
	if password {
		if count != 1 || bytes.Count(header, []byte("\n-> ")) != 1 {
			return nil, ErrInvalidSecret
		}
	} else if count != 0 {
		return nil, ErrInvalidSecret
	}
	// age v1 requires a 16-byte nonce and at least one 16-byte authentication tag.
	if prefix.Len() < len(header)+32 {
		if _, err := io.CopyN(io.Discard, reader, int64(len(header)+32-prefix.Len())); err != nil {
			return nil, ErrInvalidSecret
		}
	}
	if !bytes.HasPrefix(prefix.Bytes(), header) {
		return nil, ErrInvalidSecret
	}
	return io.MultiReader(&prefix, src), nil
}
