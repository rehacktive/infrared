package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type agentConfig struct {
	Interval   string        `yaml:"interval" json:"interval,omitempty"`
	Builds     []buildConfig `yaml:"builds" json:"builds,omitempty"`
	Images     []imageConfig `yaml:"images" json:"images,omitempty"`
	SelfUpdate bool          `yaml:"self_update" json:"self_update,omitempty"`
}

type buildConfig struct {
	Source  `yaml:",inline"`
	Out     string `yaml:"out" json:"out"`
	Exec    bool   `yaml:"exec" json:"exec,omitempty"`
	Systemd string `yaml:"systemd" json:"systemd,omitempty"`
}

type imageConfig struct {
	Source  `yaml:",inline"`
	Compose *composeConfig `yaml:"compose" json:"compose,omitempty"`
}

type composeConfig struct {
	File    string `yaml:"file" json:"file"`
	Service string `yaml:"service" json:"service"`
}

type Source struct {
	Name     string `yaml:"name" json:"name"`
	Version  string `yaml:"version" json:"version,omitempty"`
	Interval string `yaml:"interval" json:"interval,omitempty"`
}

// Only the migration API accepts YAML. Do not return parser details with
// potentially sensitive fields to callers.
func importYAML(r io.Reader, value any) error {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if dec.Decode(value) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("YAML non valido. Usa clients.yaml per i permessi o client.yaml per il piano di una VPS.")
	}
	return nil
}

func decodeJSON(r io.Reader, value any) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if dec.Decode(value) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("Richiesta JSON non valida.")
	}
	return nil
}

func (cfg agentConfig) validate(read []string) error {
	jobs, err := cfg.jobs(false)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if !slices.Contains(read, job.name) {
			return fmt.Errorf("abilita la lettura di %s per seguire il componente", job.name)
		}
	}
	if cfg.SelfUpdate && !slices.ContainsFunc(read, func(s string) bool { return strings.HasPrefix(s, "infrared-") }) {
		return errors.New("abilita la lettura di infrared-OS-ARCH per l'autoaggiornamento")
	}
	return nil
}

// Validation on the server must not touch the server filesystem or assume
// that the agent runs the same OS and architecture.
func (cfg agentConfig) jobs(onAgent bool) ([]job, error) {
	interval := 5 * time.Minute
	if cfg.Interval != "" {
		d, err := time.ParseDuration(cfg.Interval)
		if err != nil || d <= 0 {
			return nil, errors.New("intervallo non valido, ad esempio 5m")
		}
		interval = d
	}
	var jobs []job
	add := func(src Source, t target) error {
		d := interval
		if src.Interval != "" {
			var err error
			d, err = time.ParseDuration(src.Interval)
			if err != nil || d <= 0 {
				return errors.New("intervallo non valido")
			}
		}
		if !validName.MatchString(src.Name) {
			return errors.New("nome componente non valido")
		}
		if src.Version != "" && !validVersion.MatchString(src.Version) {
			return fmt.Errorf("versione non valida per %s, usa X.Y.Z", src.Name)
		}
		t.name, t.version = src.Name, src.Version
		for _, prior := range jobs {
			switch {
			case prior.name == t.name:
				return fmt.Errorf("nome duplicato: %s", t.name)
			case t.out != "" && prior.out == t.out:
				return fmt.Errorf("destinazione duplicata: %s", t.out)
			case t.composeFile != "" && prior.composeFile == t.composeFile && prior.service == t.service:
				return fmt.Errorf("servizio Compose duplicato: %s", t.service)
			}
		}
		if err := t.validateActivation(); err != nil {
			return err
		}
		jobs = append(jobs, job{target: t, interval: d})
		return nil
	}
	for i, b := range cfg.Builds {
		if !validPath(b.Out) {
			return nil, fmt.Errorf("builds[%d]: indica il percorso assoluto del file di destinazione", i)
		}
		t := target{command: "install", out: filepath.Clean(b.Out), mode: 0644}
		if b.Exec {
			t.mode = 0755
		}
		t.unit = b.Systemd
		if err := add(b.Source, t); err != nil {
			return nil, fmt.Errorf("builds[%d]: %w", i, err)
		}
	}
	for i, img := range cfg.Images {
		t := target{command: "load"}
		if img.Compose != nil {
			if !validPath(img.Compose.File) || img.Compose.Service == "" {
				return nil, fmt.Errorf("images[%d]: specifica percorso assoluto e servizio Compose", i)
			}
			t.composeFile = filepath.Clean(img.Compose.File)
			t.service = img.Compose.Service
		}
		if err := add(img.Source, t); err != nil {
			return nil, fmt.Errorf("images[%d]: %w", i, err)
		}
	}
	if onAgent {
		if cfg.SelfUpdate {
			t, err := selfTarget()
			if err != nil {
				return nil, err
			}
			if err := add(Source{Name: t.name}, t); err != nil {
				return nil, err
			}
		}
		for i := range jobs {
			if err := jobs[i].configureActivation(); err != nil {
				return nil, err
			}
		}
	}
	return jobs, nil
}

func validPath(path string) bool {
	return filepath.IsAbs(path) && !strings.ContainsRune(path, 0) && !strings.HasSuffix(path, "/") && filepath.Clean(path) != "/"
}
