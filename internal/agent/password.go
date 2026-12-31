package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"filippo.io/age"
	"golang.org/x/term"

	"infrared/internal/protocol"
	"infrared/internal/secrets"
)

var ErrWrongPassword = errors.New("password errata o Secret danneggiato")

func PromptPassword(confirm bool) (string, error) {
	read := func(prompt string) (string, error) {
		fmt.Fprint(os.Stderr, prompt)
		input, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", errors.New("inserisci la password da un terminale interattivo")
		}
		defer clear(input)
		if len(input) == 0 {
			return "", errors.New("password vuota")
		}
		return string(input), nil
	}
	pass, err := read("Password del Secret: ")
	if err != nil {
		return "", err
	}
	if confirm {
		again, err := read("Conferma password: ")
		if err != nil {
			return "", err
		}
		if pass != again {
			return "", errors.New("le password non coincidono")
		}
	}
	return pass, nil
}

func (c *Client) DownloadPassword(ctx context.Context, r protocol.Release, out, pass string) error {
	if !r.Secret || !r.PasswordProtected {
		return secrets.ErrInvalidSecret
	}
	key, err := age.NewScryptIdentity(pass)
	if err != nil {
		return ErrWrongPassword
	}
	key.SetMaxWorkFactor(18)
	dir := filepath.Dir(out)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	blob, err := c.download(ctx, r, dir)
	if err != nil {
		return err
	}
	defer os.Remove(blob)
	f, err := os.Open(blob)
	if err != nil {
		return err
	}
	defer f.Close()
	reader, err := age.Decrypt(f, key)
	if err != nil {
		return ErrWrongPassword
	}
	tmp, err := os.CreateTemp(dir, ".infrared-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	// Only expose the destination once age has authenticated the last chunk.
	_, err = io.Copy(tmp, reader)
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		var diskError *os.PathError
		if errors.As(err, &diskError) {
			return err
		}
		return ErrWrongPassword
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), out)
}
