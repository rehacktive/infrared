package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"infrared/internal/protocol"
)

type Client struct {
	base, token      string
	HTTP             *http.Client
	installedSecrets sync.Map // component name -> secretFingerprint, process-local only
}

func NewClient(base, token string, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && protocol.Loopback(u.Hostname()))) {
		return nil, errors.New("INFRARED_URL deve essere HTTPS o HTTP su localhost")
	}
	return &Client{base: strings.TrimRight(base, "/"), token: token, HTTP: &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (c *Client) Get(ctx context.Context, path string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", path, resp.Status)
	}
	return resp.Body, nil
}

func (c *Client) List(ctx context.Context) ([]protocol.Release, error) {
	body, err := c.Get(ctx, "/v1/releases")
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var all []protocol.Release
	if err := json.NewDecoder(body).Decode(&all); err != nil {
		return nil, err
	}
	for _, r := range all {
		if err := r.Validate(); err != nil {
			return nil, err
		}
	}
	return all, nil
}

func readToken() (string, error) {
	token := os.Getenv("INFRARED_TOKEN")
	if token == "" || strings.ContainsAny(token, " \n\t\r") {
		return "", errors.New("imposta INFRARED_TOKEN con un valore senza spazi")
	}
	return token, nil
}

func ConfiguredClient(base string) (*Client, error) {
	token, err := readToken()
	if err != nil {
		return nil, err
	}
	return clientForServer(base, token)
}

func clientForServer(base, token string) (*Client, error) {
	if base == "" {
		base = os.Getenv("INFRARED_URL")
	}
	if base == "" {
		base = "http://127.0.0.1:8080"
	}
	return NewClient(base, token, 30*time.Minute)
}
