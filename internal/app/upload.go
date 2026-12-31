package app

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"infrared/internal/protocol"
	"infrared/internal/secrets"
)

func (s releaseHandler) receive(w http.ResponseWriter, req *http.Request, publisher string, limit int64) {
	if req.ContentLength < 0 {
		http.Error(w, "Content-Length obbligatorio", http.StatusLengthRequired)
		return
	}
	if req.ContentLength > limit {
		http.Error(w, "release troppo grande", http.StatusRequestEntityTooLarge)
		return
	}
	r := protocol.Release{
		Name: req.PathValue("name"), Version: req.PathValue("version"),
		Size: req.ContentLength, SHA256: req.Header.Get("X-Infrared-SHA256"),
		Image: req.Header.Get("X-Infrared-Image"), ImageID: req.Header.Get("X-Infrared-Image-ID"),
	}
	if err := r.Validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.saveUpload(w, req, publisher, limit, r)
}

func (s releaseHandler) saveUpload(w http.ResponseWriter, req *http.Request, publisher string, limit int64, r protocol.Release) {
	switch req.Header.Get("X-Infrared-Type") {
	case "", "file":
	case "secret":
		r.Secret = true
	case "secret-password":
		r.Secret, r.PasswordProtected = true, true
	default:
		http.Error(w, "Tipo di file non valido.", http.StatusBadRequest)
		return
	}
	body := http.MaxBytesReader(w, req.Body, limit)
	saved, err := s.Upload(req.Context(), r, body, func(n int64) error {
		if n != req.ContentLength {
			return io.ErrUnexpectedEOF
		}
		return req.Context().Err()
	})
	if err != nil {
		switch {
		case errors.Is(err, secrets.ErrInvalidSecret), errors.Is(err, secrets.ErrSecretType):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case errors.Is(err, protocol.ErrPublished):
			http.Error(w, protocol.ErrPublished.Error(), http.StatusConflict)
		case errors.Is(err, protocol.ErrContentMismatch), errors.Is(err, io.ErrUnexpectedEOF):
			http.Error(w, protocol.ErrContentMismatch.Error(), http.StatusBadRequest)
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
