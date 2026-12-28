package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

func taggedImage(image string) bool {
	last := image[strings.LastIndex(image, "/")+1:]
	repo, tag, ok := strings.Cut(last, ":")
	return ok && repo != "" && tag != "" && !strings.HasPrefix(image, "-") && !strings.ContainsAny(image, "@ \t\r\n")
}

func imageID(ctx context.Context, image string) (string, error) {
	// A missing tag yields empty output. A daemon failure must stop the
	// client before it downloads a potentially large archive.
	cmd := exec.CommandContext(ctx, "docker", "image", "ls", "--quiet", "--no-trunc", image)
	cmd.Env = toolEnvironment()
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("docker image ls: %s (%w)", bytes.TrimSpace(exit.Stderr), err)
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (s store) publishImage(ctx context.Context, r release) (release, error) {
	if !taggedImage(r.Image) {
		return r, fmt.Errorf("specifica un'immagine con tag, ad esempio app:1.2.3")
	}
	id, err := imageID(ctx, r.Image)
	if err != nil {
		return r, err
	}
	if id == "" {
		return r, fmt.Errorf("immagine locale assente: %s", r.Image)
	}
	r.ImageID = id
	return s.publish(r, func(w io.Writer) error {
		cmd := exec.CommandContext(ctx, "docker", "image", "save", r.Image)
		cmd.Env = toolEnvironment()
		cmd.Stdout = w
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
		after, err := imageID(ctx, r.Image)
		if err != nil {
			return err
		}
		if after != id {
			return fmt.Errorf("il tag %s è cambiato durante il salvataggio", r.Image)
		}
		return nil
	})
}

func loadImage(ctx context.Context, r release, path string) error {
	cmd := exec.CommandContext(ctx, "docker", "image", "load", "--input", path)
	cmd.Env = toolEnvironment()
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	id, err := imageID(ctx, r.Image)
	if err != nil {
		return err
	}
	if id != r.ImageID {
		return fmt.Errorf("ID inatteso per %s dopo docker load", r.Image)
	}
	return nil
}
