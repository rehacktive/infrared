package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"infrared/internal/protocol"
)

type Config struct {
	Interval   string        `yaml:"interval" json:"interval,omitempty"`
	Builds     []BuildConfig `yaml:"builds" json:"builds,omitempty"`
	Images     []ImageConfig `yaml:"images" json:"images,omitempty"`
	SelfUpdate bool          `yaml:"self_update" json:"self_update,omitempty"`
}

type BuildConfig struct {
	Source  `yaml:",inline"`
	Out     string `yaml:"out" json:"out"`
	Exec    bool   `yaml:"exec" json:"exec,omitempty"`
	Systemd string `yaml:"systemd" json:"systemd,omitempty"`
}

type ImageConfig struct {
	Source  `yaml:",inline"`
	Compose *ComposeConfig `yaml:"compose" json:"compose,omitempty"`
}

type ComposeConfig struct {
	File    string `yaml:"file" json:"file"`
	Service string `yaml:"service" json:"service"`
}

type Source struct {
	Name     string `yaml:"name" json:"name"`
	Version  string `yaml:"version" json:"version,omitempty"`
	Interval string `yaml:"interval" json:"interval,omitempty"`
}

func (cfg Config) Validate(read []string) error {
	jobs, err := cfg.jobs(false)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if !slices.Contains(read, job.Name) {
			return fmt.Errorf("abilita la lettura di %s per seguire il componente", job.Name)
		}
	}
	if cfg.SelfUpdate && !slices.ContainsFunc(read, func(s string) bool { return strings.HasPrefix(s, "infrared-") }) {
		return errors.New("abilita la lettura di infrared-OS-ARCH per l'autoaggiornamento")
	}
	return nil
}

// Validation on the server must not touch the server filesystem or assume
// that the agent runs the same OS and architecture.
func (cfg Config) jobs(onAgent bool) ([]job, error) {
	interval := 5 * time.Minute
	if cfg.Interval != "" {
		d, err := time.ParseDuration(cfg.Interval)
		if err != nil || d <= 0 {
			return nil, errors.New("intervallo non valido, ad esempio 5m")
		}
		interval = d
	}
	var jobs []job
	add := func(src Source, t Target) error {
		d := interval
		if src.Interval != "" {
			var err error
			d, err = time.ParseDuration(src.Interval)
			if err != nil || d <= 0 {
				return errors.New("intervallo non valido")
			}
		}
		if !protocol.ValidName.MatchString(src.Name) {
			return errors.New("nome componente non valido")
		}
		if src.Version != "" && !protocol.ValidVersion.MatchString(src.Version) {
			return fmt.Errorf("versione non valida per %s, usa X.Y.Z", src.Name)
		}
		t.Name, t.version = src.Name, src.Version
		for _, prior := range jobs {
			switch {
			case prior.Name == t.Name:
				return fmt.Errorf("nome duplicato: %s", t.Name)
			case t.Out != "" && prior.Out == t.Out:
				return fmt.Errorf("destinazione duplicata: %s", t.Out)
			case t.composeFile != "" && prior.composeFile == t.composeFile && prior.service == t.service:
				return fmt.Errorf("servizio Compose duplicato: %s", t.service)
			}
		}
		if err := t.validateActivation(); err != nil {
			return err
		}
		jobs = append(jobs, job{Target: t, interval: d})
		return nil
	}
	for i, b := range cfg.Builds {
		if !validPath(b.Out) {
			return nil, fmt.Errorf("builds[%d]: indica il percorso assoluto del file di destinazione", i)
		}
		t := Target{Command: "install", Out: filepath.Clean(b.Out), Mode: 0644}
		if b.Exec {
			t.Mode = 0755
		}
		t.unit = b.Systemd
		if err := add(b.Source, t); err != nil {
			return nil, fmt.Errorf("builds[%d]: %w", i, err)
		}
	}
	for i, img := range cfg.Images {
		t := Target{Command: "load"}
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
			if err := add(Source{Name: t.Name}, t); err != nil {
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

// A component name is unique across builds and images in a validated plan.
func (cfg *Config) Source(component string) (*Source, bool) {
	for i := range cfg.Builds {
		if cfg.Builds[i].Name == component {
			return &cfg.Builds[i].Source, false
		}
	}
	for i := range cfg.Images {
		if cfg.Images[i].Name == component {
			return &cfg.Images[i].Source, true
		}
	}
	return nil, false
}

func (cfg Config) Fingerprint() string {
	data, _ := json.Marshal(cfg)
	return protocol.TokenHash(string(data))
}
