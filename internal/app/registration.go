package app

import (
	"log"
	"net/http"

	"filippo.io/age"

	"infrared/internal/protocol"
)

func validAgentKey(key string) bool {
	if pub, err := age.ParseX25519Recipient(key); err == nil {
		return pub.String() == key
	}
	pub, err := age.ParseHybridRecipient(key)
	return err == nil && pub.String() == key
}

func (p accessPolicy) registerAgentKey(w http.ResponseWriter, r *http.Request, name string, _ clientGrant) {
	var key protocol.KeyRegistration
	if protocol.DecodeJSON(http.MaxBytesReader(w, r.Body, 8192), &key) != nil || !validAgentKey(key.PublicKey) {
		http.Error(w, "Chiave pubblica age non valida.", http.StatusBadRequest)
		return
	}
	// Bind enrollment to the original bearer even if it is revoked after
	// authorization. The first public key wins, identical retries succeed.
	res, err := p.db.ExecContext(r.Context(), `INSERT INTO agent_keys(client, public_key)
		SELECT name,? FROM clients WHERE name=? AND token_sha256=?
		ON CONFLICT(client) DO UPDATE SET public_key=excluded.public_key
		WHERE agent_keys.public_key=excluded.public_key`, key.PublicKey, name, bearerHash(r))
	if err != nil {
		log.Print(err)
		http.Error(w, "Registrazione chiave non disponibile.", http.StatusServiceUnavailable)
		return
	}
	count, err := res.RowsAffected()
	if err != nil {
		http.Error(w, "Registrazione chiave non disponibile.", http.StatusServiceUnavailable)
		return
	}
	if count == 0 {
		http.Error(w, "Chiave incompatibile con la registrazione corrente.", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
