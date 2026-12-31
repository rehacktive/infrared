package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"infrared/internal/protocol"
)

type activation struct {
	unit                 string
	composeFile, service string
	pending              string
}

var serviceUnit = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:@-]*\.service$`)

func (t *Target) validateActivation() error {
	if t.unit == "" && t.composeFile == "" && t.service == "" {
		return nil
	}
	if t.Command == "install" {
		if !strings.HasSuffix(t.unit, ".service") {
			t.unit += ".service"
		}
		if !serviceUnit.MatchString(t.unit) {
			return errors.New("specifica un solo servizio systemd, ad esempio api.service")
		}
	} else {
		if t.composeFile == "" || t.composeFile == "-" || !protocol.ValidName.MatchString(t.service) {
			return errors.New("specifica -compose-file FILE e -compose-service SERVIZIO")
		}
	}
	return nil
}

func (t *Target) configureActivation() error {
	if err := t.validateActivation(); err != nil {
		return err
	}
	if t.unit == "" && t.composeFile == "" {
		return nil
	}
	path := t.Out
	if t.composeFile != "" {
		path = t.composeFile
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(cache, "infrared")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	key := sha256.Sum256([]byte(strings.Join([]string{t.Command, t.Name, abs, t.unit, t.service}, "\x00")))
	t.pending = filepath.Join(dir, fmt.Sprintf("%x.pending", key))
	return nil
}

// Docker can keep several tags locally. Loading may be a no-op on rollback
// even though Compose is still using the newer tag.
func (a activation) composeChanged(r protocol.Release, manual bool) (bool, error) {
	active, err := os.ReadFile(a.pending + ".active")
	if os.IsNotExist(err) {
		return manual, nil
	}
	return string(active) != r.Image+"\n"+r.ImageID, err
}

// Keep a failed activation retryable even across one-shot invocations.
// Only the current release and the locally selected service may be retried.
func (t Target) activate(ctx context.Context, r protocol.Release, changed bool) error {
	if changed {
		if err := os.WriteFile(t.pending, []byte(r.SHA256), 0600); err != nil {
			return err
		}
	} else {
		data, err := os.ReadFile(t.pending)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if string(data) != r.SHA256 {
			return os.Remove(t.pending)
		}
	}

	var cmd *exec.Cmd
	if t.unit != "" {
		cmd = exec.CommandContext(ctx, "systemctl", "--no-ask-password", "restart", "--", t.unit)
		cmd.Env = ToolEnvironment()
	} else {
		var err error
		cmd, err = t.composeUp(ctx, r.Image)
		if err != nil {
			return err
		}
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s@%s installata, attivazione fallita (%s): %w", r.Name, r.Version, cmd, err)
	}
	log.Printf("%s@%s attivata (%s)", r.Name, r.Version, cmd)
	if t.composeFile != "" {
		if err := os.WriteFile(t.pending+".active", []byte(r.Image+"\n"+r.ImageID), 0600); err != nil {
			return err
		}
	}
	return os.Remove(t.pending)
}

func (a activation) composeUp(ctx context.Context, image string) (*exec.Cmd, error) {
	compose := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, "docker", append([]string{"compose", "-f", a.composeFile}, args...)...)
		cmd.Env = append(ToolEnvironment(), "INFRARED_IMAGE="+image, "COMPOSE_REMOVE_ORPHANS=false")
		return cmd
	}
	config := compose("config", "--format", "json", "--no-env-resolution", a.service)
	config.Stderr = os.Stderr
	out, err := config.Output()
	if err != nil {
		return nil, fmt.Errorf("configurazione Compose per %s: %w", a.service, err)
	}
	var project struct {
		Services map[string]struct{ Image string }
	}
	if err := json.Unmarshal(out, &project); err != nil {
		return nil, fmt.Errorf("configurazione Compose: %w", err)
	}
	if project.Services[a.service].Image != image {
		return nil, fmt.Errorf("il servizio %s deve usare l'immagine %s, verifica INFRARED_IMAGE", a.service, image)
	}
	return compose("up", "-d", "--no-deps", "--force-recreate", "--no-build", "--pull", "never", a.service), nil
}
