package agent

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"infrared/internal/protocol"
)

func ImageID(ctx context.Context, image string) (string, error) {
	// A missing tag yields empty output. A daemon failure must stop the
	// client before it downloads a potentially large archive.
	cmd := exec.CommandContext(ctx, "docker", "image", "ls", "--quiet", "--no-trunc", image)
	cmd.Env = ToolEnvironment()
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("docker image ls: %s (%w)", bytes.TrimSpace(exit.Stderr), err)
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func loadImage(ctx context.Context, r protocol.Release, path string) error {
	cmd := exec.CommandContext(ctx, "docker", "image", "load", "--input", path)
	cmd.Env = ToolEnvironment()
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	id, err := ImageID(ctx, r.Image)
	if err != nil {
		return err
	}
	if id != r.ImageID {
		return fmt.Errorf("ID inatteso per %s dopo docker load", r.Image)
	}
	return nil
}

// Docker, Compose and systemctl don't need the client's Infrared credentials.
func ToolEnvironment() []string {
	env := os.Environ()
	filtered := env[:0]
	for _, item := range env {
		if !strings.HasPrefix(item, "INFRARED_TOKEN=") && !strings.HasPrefix(item, "INFRARED_PUSH_TOKEN=") && !strings.HasPrefix(item, "INFRARED_ADMIN_TOKEN=") && !strings.HasPrefix(item, "INFRARED_AGE_KEY_FILE=") {
			filtered = append(filtered, item)
		}
	}
	return filtered
}
