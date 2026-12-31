package protocol

import (
	"encoding/json"
	"errors"
	"io"

	"net"

	"go.yaml.in/yaml/v3"
)

// Only the migration API accepts YAML. Do not return parser details with
// potentially sensitive fields to callers.
func ImportYAML(r io.Reader, value any) error {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if dec.Decode(value) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("YAML non valido. Usa clients.yaml per i permessi o client.yaml per il piano di una VPS.")
	}
	return nil
}

func DecodeJSON(r io.Reader, value any) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if dec.Decode(value) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("Richiesta JSON non valida.")
	}
	return nil
}

func Loopback(host string) bool {
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}
