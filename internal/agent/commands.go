package agent

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"infrared/internal/protocol"
)

func RunCommand(ctx context.Context, command string, flags *flag.FlagSet, args []string) error {
	t := Target{Command: command, Mode: 0644}
	var interval time.Duration
	var executable bool
	if command != "list" {
		flags.DurationVar(&interval, "interval", 0, "intervallo tra controlli, ad esempio 5m")
	}
	if command == "install" {
		flags.StringVar(&t.Out, "out", "", "percorso del file da installare")
		flags.BoolVar(&executable, "exec", false, "installa con permessi 0755")
		flags.StringVar(&t.unit, "systemd", "", "servizio systemd da riavviare dopo l'installazione")
	}
	if command == "load" {
		flags.StringVar(&t.composeFile, "compose-file", "", "file Docker Compose che usa ${INFRARED_IMAGE}")
		flags.StringVar(&t.service, "compose-service", "", "servizio Compose da ricreare dopo il caricamento")
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if interval < 0 {
		return errors.New("intervallo negativo")
	}
	switch command {
	case "list", "self-update":
		if flags.NArg() != 0 {
			return fmt.Errorf("argomenti inattesi per %s", command)
		}
		if command == "self-update" {
			var err error
			t, err = selfTarget()
			if err != nil {
				return err
			}
		}
	case "install", "load":
		var pinned bool
		t.Name, t.version, pinned = strings.Cut(flags.Arg(0), "@")
		if flags.NArg() != 1 || !protocol.ValidName.MatchString(t.Name) || (pinned && !protocol.ValidVersion.MatchString(t.version)) {
			return errors.New("specifica NOME o NOME@X.Y.Z")
		}
		if pinned && interval != 0 {
			return errors.New("per seguire gli aggiornamenti usa solo NOME")
		}
		if command == "install" && t.Out == "" {
			return errors.New("specifica -out FILE")
		}
		if executable {
			t.Mode = 0755
		}
		if err := t.configureActivation(); err != nil {
			return err
		}
	}
	c, err := ConfiguredClient("")
	if err != nil {
		return err
	}
	if command == "list" {
		all, err := c.List(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "NOME\tVERSIONE\tBYTE\tCONTENUTO\tSHA256")
		for _, r := range all {
			kind := r.Image
			if kind == "" {
				kind = "file"
			}
			if r.Secret {
				kind = "secret (VPS)"
			}
			if r.PasswordProtected {
				kind = "secret (password)"
			}
			fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n", r.Name, r.Version, r.Size, kind, r.SHA256)
		}
		return w.Flush()
	}
	return c.Sync(ctx, t, interval)
}
