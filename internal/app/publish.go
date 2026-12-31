package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/storage"
)

func publishImage(ctx context.Context, s storage.Disk, r protocol.Release) (protocol.Release, error) {
	if !protocol.TaggedImage(r.Image) {
		return r, fmt.Errorf("specifica un'immagine con tag, ad esempio app:1.2.3")
	}
	id, err := agent.ImageID(ctx, r.Image)
	if err != nil {
		return r, err
	}
	if id == "" {
		return r, fmt.Errorf("immagine locale assente: %s", r.Image)
	}
	r.ImageID = id
	return s.Publish(r, func(w io.Writer) error {
		cmd := exec.CommandContext(ctx, "docker", "image", "save", r.Image)
		cmd.Env = agent.ToolEnvironment()
		cmd.Stdout = w
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
		after, err := agent.ImageID(ctx, r.Image)
		if err != nil {
			return err
		}
		if after != id {
			return fmt.Errorf("il tag %s è cambiato durante il salvataggio", r.Image)
		}
		return nil
	})
}
