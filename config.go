package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"go.yaml.in/yaml/v3"
)

type agentConfig struct {
	Server   string        `yaml:"server"`
	Interval time.Duration `yaml:"interval"`
	Builds   []struct {
		Source  `yaml:",inline"`
		Out     string `yaml:"out"`
		Exec    bool   `yaml:"exec"`
		Systemd string `yaml:"systemd"`
	} `yaml:"builds"`
	Images []struct {
		Source  `yaml:",inline"`
		Compose *struct {
			File    string `yaml:"file"`
			Service string `yaml:"service"`
		} `yaml:"compose"`
	} `yaml:"images"`
	SelfUpdate bool `yaml:"self_update"`
}

type Source struct {
	Name     string         `yaml:"name"`
	Version  string         `yaml:"version"`
	Interval *time.Duration `yaml:"interval"`
}

type plan struct {
	server string
	jobs   []job
}

func decodeYAML(path string, value any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return decodeYAMLReader(f, value)
}

func decodeYAMLReader(f io.Reader, value any) error {
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(value); err != nil {
		return fmt.Errorf("configurazione YAML: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("specifica un solo documento YAML")
	}
	return nil
}

func readConfig(path string) (plan, error) {
	cfg := agentConfig{Interval: 5 * time.Minute}
	if err := decodeYAML(path, &cfg); err != nil {
		return plan{}, err
	}
	if cfg.Interval <= 0 {
		return plan{}, errors.New("interval deve essere positivo, ad esempio 5m")
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return plan{}, err
	}
	local := func(p string) string {
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(dir, p)
	}

	p := plan{server: cfg.Server}
	for i, b := range cfg.Builds {
		if b.Out == "" {
			return plan{}, fmt.Errorf("builds[%d]: manca out", i)
		}
		t := target{command: "install", out: local(b.Out), mode: 0644}
		if b.Exec {
			t.mode = 0755
		}
		t.unit = b.Systemd
		if err := p.add(b.Source, t, cfg.Interval); err != nil {
			return plan{}, fmt.Errorf("builds[%d]: %w", i, err)
		}
	}
	for i, img := range cfg.Images {
		t := target{command: "load"}
		if img.Compose != nil {
			if img.Compose.File == "" || img.Compose.File == "-" || img.Compose.Service == "" {
				return plan{}, fmt.Errorf("images[%d]: compose richiede file e service", i)
			}
			t.composeFile = local(img.Compose.File)
			t.service = img.Compose.Service
		}
		if err := p.add(img.Source, t, cfg.Interval); err != nil {
			return plan{}, fmt.Errorf("images[%d]: %w", i, err)
		}
	}
	if cfg.SelfUpdate {
		t, err := selfTarget()
		if err != nil {
			return plan{}, err
		}
		if err := p.add(Source{Name: t.name}, t, cfg.Interval); err != nil {
			return plan{}, err
		}
	}
	if len(p.jobs) == 0 {
		return plan{}, errors.New("configura almeno una build, un'immagine o self_update")
	}
	return p, nil
}

func (p *plan) add(src Source, t target, interval time.Duration) error {
	if src.Interval != nil {
		interval = *src.Interval
	}
	if interval <= 0 {
		return errors.New("interval deve essere positivo")
	}
	if !validName.MatchString(src.Name) {
		return fmt.Errorf("name non valido: %q", src.Name)
	}
	if src.Version != "" && !validVersion.MatchString(src.Version) {
		return fmt.Errorf("version non valida per %s, usa X.Y.Z", src.Name)
	}
	t.name, t.version = src.Name, src.Version
	for _, prior := range p.jobs {
		switch {
		case prior.name == t.name:
			return fmt.Errorf("nome duplicato: %s", t.name)
		case t.out != "" && prior.out == t.out:
			return fmt.Errorf("destinazione duplicata: %s", t.out)
		case t.composeFile != "" && prior.composeFile == t.composeFile && prior.service == t.service:
			return fmt.Errorf("servizio Compose duplicato: %s in %s", t.service, t.composeFile)
		}
	}
	if err := t.configureActivation(); err != nil {
		return err
	}
	p.jobs = append(p.jobs, job{target: t, interval: interval})
	return nil
}
