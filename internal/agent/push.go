package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"infrared/internal/protocol"
)

func PushClient() (*Client, error) {
	token := os.Getenv("INFRARED_PUSH_TOKEN")
	if token == "" {
		token = os.Getenv("INFRARED_TOKEN")
	}
	if !protocol.ValidDigest.MatchString(token) {
		return nil, errors.New("imposta INFRARED_TOKEN con il token del client oppure usa INFRARED_PUSH_TOKEN")
	}
	return clientForServer("", token)
}

func (c *Client) Push(ctx context.Context, dir string, r protocol.Release) error {
	f, err := os.Open(filepath.Join(dir, "blob"))
	if err != nil {
		return err
	}
	defer f.Close()
	path := "/v1/files/" + r.Name + "/" + r.Version
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.base+path, f)
	if err != nil {
		return err
	}
	req.ContentLength = r.Size
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Expect", "100-continue")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("X-Infrared-SHA256", r.SHA256)
	if r.Secret {
		req.Header.Set("X-Infrared-Type", r.ComponentType())
	}
	if r.Image != "" {
		req.Header.Set("X-Infrared-Image", r.Image)
		req.Header.Set("X-Infrared-Image-ID", r.ImageID)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("push %s@%s: %s", r.Name, r.Version, resp.Status)
	}
	var saved protocol.Release
	if err := json.NewDecoder(resp.Body).Decode(&saved); err != nil {
		return err
	}
	if saved != r {
		return errors.New("la release confermata dal server differisce da quella inviata")
	}
	return nil
}
