package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
)

func pushClient() (*client, error) {
	token := os.Getenv("INFRARED_PUSH_TOKEN")
	if !validDigest.MatchString(token) {
		return nil, errors.New("imposta INFRARED_PUSH_TOKEN con la credenziale generata da infrared push-token")
	}
	return clientForServer("", token)
}

func (c *client) push(ctx context.Context, s store, r release) error {
	f, err := os.Open(filepath.Join(s.path(r.Name, r.Version), "blob"))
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
	if r.Image != "" {
		req.Header.Set("X-Infrared-Image", r.Image)
		req.Header.Set("X-Infrared-Image-ID", r.ImageID)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("push %s@%s: %s", r.Name, r.Version, resp.Status)
	}
	var saved release
	if err := json.NewDecoder(resp.Body).Decode(&saved); err != nil {
		return err
	}
	if saved != r {
		return errors.New("la release confermata dal server differisce da quella inviata")
	}
	return nil
}

func (s store) routes(readToken string, policy pushPolicy) (http.Handler, error) {
	if policy.path == "" {
		return s.handler(readToken), nil
	}
	if policy.maxBytes <= 0 {
		return nil, errors.New("-max-push-bytes deve essere positivo")
	}
	if _, err := policy.publishers(readToken); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/", s.handler(readToken))
	mux.HandleFunc("PUT /v1/files/{name}/{version}", func(w http.ResponseWriter, req *http.Request) {
		// Read the current grants before accepting the body, including after a revocation.
		clients, err := policy.publishers(readToken)
		if err != nil {
			log.Print(err)
			http.Error(w, "push non disponibile", http.StatusServiceUnavailable)
			return
		}
		name, status := authorizePush(req, clients)
		if status != http.StatusOK {
			http.Error(w, "push non autorizzato", status)
			return
		}
		s.receive(w, req, name, policy.maxBytes)
	})
	return mux, nil
}

func (s store) receive(w http.ResponseWriter, req *http.Request, publisher string, limit int64) {
	if req.ContentLength < 0 {
		http.Error(w, "Content-Length obbligatorio", http.StatusLengthRequired)
		return
	}
	if req.ContentLength > limit {
		http.Error(w, "release troppo grande", http.StatusRequestEntityTooLarge)
		return
	}
	r := release{
		Name: req.PathValue("name"), Version: req.PathValue("version"),
		Size: req.ContentLength, SHA256: req.Header.Get("X-Infrared-SHA256"),
		Image: req.Header.Get("X-Infrared-Image"), ImageID: req.Header.Get("X-Infrared-Image-ID"),
	}
	if err := r.validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	body := http.MaxBytesReader(w, req.Body, limit)
	saved, err := s.publish(r, func(w io.Writer) error {
		if _, err := io.Copy(w, body); err != nil {
			return err
		}
		return req.Context().Err()
	})
	if err != nil {
		switch {
		case errors.Is(err, errPublished):
			http.Error(w, errPublished.Error(), http.StatusConflict)
		case errors.Is(err, errContentMismatch), errors.Is(err, io.ErrUnexpectedEOF):
			http.Error(w, errContentMismatch.Error(), http.StatusBadRequest)
		default:
			log.Printf("push %s@%s da %s: %v", r.Name, r.Version, publisher, err)
			http.Error(w, "pubblicazione fallita", http.StatusInternalServerError)
		}
		return
	}
	log.Printf("%s@%s pubblicata da %s", r.Name, r.Version, publisher)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(saved)
}
