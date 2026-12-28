package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
)

const usage = `Infrared • distribuzione di build e immagini Docker

  infrared publish [-data DIR] (-file FILE | -image REPO:TAG) NOME@X.Y.Z
  infrared push (-file FILE | -image REPO:TAG) NOME@X.Y.Z
  infrared client-token
  infrared serve [-data DIR] [-listen HOST:PORT] [-cert FILE -key FILE] [-clients FILE [-web]] [-max-push-bytes N]
  infrared list
  infrared agent -config FILE [-once]
  infrared install -out FILE [-exec] [-systemd UNIT] [-interval 5m] NOME[@X.Y.Z]
  infrared load [-compose-file FILE -compose-service SERVIZIO] [-interval 5m] NOME[@X.Y.Z]
  infrared self-update [-interval 5m]

Imposta INFRARED_URL e INFRARED_TOKEN sul client. INFRARED_PUSH_TOKEN ha precedenza per il push.
agent resta attivo salvo -once. Gli altri comandi senza -interval effettuano un solo controllo.`

func main() {
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) && !errors.Is(err, context.Canceled) {
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	switch command {
	case "client-token", "read-token", "push-token":
		if len(args) != 1 {
			return fmt.Errorf("uso: infrared %s", command)
		}
		if command == "push-token" {
			return generateToken(os.Stdout, "INFRARED_PUSH_TOKEN")
		}
		return generateToken(os.Stdout, "INFRARED_TOKEN")
	case "publish", "push":
		var data string
		if command == "publish" {
			flags.StringVar(&data, "data", "./data", "directory delle release")
		}
		file := flags.String("file", "", "file da pubblicare")
		image := flags.String("image", "", "immagine Docker locale con tag")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		name, version, _ := strings.Cut(flags.Arg(0), "@")
		if flags.NArg() != 1 || (*file == "") == (*image == "") || !validName.MatchString(name) || !validVersion.MatchString(version) {
			return fmt.Errorf("uso: infrared %s (-file FILE | -image REPO:TAG) NOME@X.Y.Z", command)
		}
		var remote *client
		if command == "push" {
			var err error
			remote, err = pushClient()
			if err != nil {
				return err
			}
			// Snapshot the content with the same metadata and digest as a local publication.
			data, err = os.MkdirTemp("", "infrared-push-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(data)
		}
		s := store(data)
		r := release{Name: name, Version: version, Image: *image}
		var err error
		if *image != "" {
			r, err = s.publishImage(ctx, r)
		} else {
			f, openErr := os.Open(*file)
			if openErr != nil {
				return openErr
			}
			defer f.Close()
			r, err = s.publish(r, func(w io.Writer) error {
				_, err := io.Copy(w, f)
				return err
			})
		}
		if err != nil {
			return err
		}
		if remote != nil {
			if err := remote.push(ctx, s, r); err != nil {
				return err
			}
		}
		fmt.Printf("%s@%s pubblicata  %s\n", r.Name, r.Version, r.SHA256)
		return nil
	case "serve":
		data := flags.String("data", "./data", "directory delle release")
		addr := flags.String("listen", "127.0.0.1:8080", "indirizzo di ascolto")
		cert := flags.String("cert", "", "certificato TLS")
		key := flags.String("key", "", "chiave TLS")
		var policy accessPolicy
		web := flags.Bool("web", false, "abilita /admin/ con -clients e INFRARED_ADMIN_TOKEN")
		flags.StringVar(&policy.clients, "clients", "", "file YAML con permessi read e write per client")
		flags.StringVar(&policy.readers, "readers", "", "file di lettura nel formato precedente")
		flags.StringVar(&policy.publishers, "publishers", "", "file di pubblicazione nel formato precedente")
		flags.Int64Var(&policy.maxBytes, "max-push-bytes", 10<<30, "dimensione massima di ogni push in byte")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("argomenti inattesi per serve")
		}
		if *web {
			admin := os.Getenv("INFRARED_ADMIN_TOKEN")
			if policy.clients == "" || !validDigest.MatchString(admin) {
				return errors.New("-web richiede -clients e INFRARED_ADMIN_TOKEN (64 cifre esadecimali minuscole)")
			}
			policy.adminHash = tokenHash(admin)
		}
		var token string
		if policy.clients == "" && policy.readers == "" {
			var err error
			token, err = readToken()
			if err != nil {
				return err
			}
		}
		return store(*data).serve(ctx, *addr, *cert, *key, token, policy)
	case "agent":
		path := flags.String("config", "", "file YAML dei componenti da gestire")
		once := flags.Bool("once", false, "applica la configurazione una sola volta")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *path == "" || flags.NArg() != 0 {
			return errors.New("uso: infrared agent -config FILE [-once]")
		}
		cfg, err := readConfig(*path)
		if err != nil {
			return fmt.Errorf("%s: %w", *path, err)
		}
		c, err := configuredClient(cfg.server)
		if err != nil {
			return err
		}
		return c.watch(ctx, cfg.jobs, *once)
	case "list", "install", "load", "self-update":
		return runClient(ctx, command, flags, args[1:])
	default:
		return fmt.Errorf("comando sconosciuto %q\n%s", command, usage)
	}
}

func readToken() (string, error) {
	token := os.Getenv("INFRARED_TOKEN")
	if token == "" || strings.ContainsAny(token, " \n\t\r") {
		return "", errors.New("imposta INFRARED_TOKEN con un valore senza spazi")
	}
	return token, nil
}

// Docker, Compose and systemctl don't need the client's Infrared credentials.
func toolEnvironment() []string {
	env := os.Environ()
	filtered := env[:0]
	for _, item := range env {
		if !strings.HasPrefix(item, "INFRARED_TOKEN=") && !strings.HasPrefix(item, "INFRARED_PUSH_TOKEN=") && !strings.HasPrefix(item, "INFRARED_ADMIN_TOKEN=") {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func runClient(ctx context.Context, command string, flags *flag.FlagSet, args []string) error {
	t := target{command: command, mode: 0644}
	var interval time.Duration
	var executable bool
	if command != "list" {
		flags.DurationVar(&interval, "interval", 0, "intervallo tra controlli, ad esempio 5m")
	}
	if command == "install" {
		flags.StringVar(&t.out, "out", "", "percorso del file da installare")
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
		t.name, t.version, pinned = strings.Cut(flags.Arg(0), "@")
		if flags.NArg() != 1 || !validName.MatchString(t.name) || (pinned && !validVersion.MatchString(t.version)) {
			return errors.New("specifica NOME o NOME@X.Y.Z")
		}
		if pinned && interval != 0 {
			return errors.New("per seguire gli aggiornamenti usa solo NOME")
		}
		if command == "install" && t.out == "" {
			return errors.New("specifica -out FILE")
		}
		if executable {
			t.mode = 0755
		}
		if err := t.configureActivation(); err != nil {
			return err
		}
	}
	c, err := configuredClient("")
	if err != nil {
		return err
	}
	if command == "list" {
		all, err := c.list(ctx)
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
			fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n", r.Name, r.Version, r.Size, kind, r.SHA256)
		}
		return w.Flush()
	}
	return c.sync(ctx, t, interval)
}

func configuredClient(base string) (*client, error) {
	token, err := readToken()
	if err != nil {
		return nil, err
	}
	return clientForServer(base, token)
}

func clientForServer(base, token string) (*client, error) {
	if base == "" {
		base = os.Getenv("INFRARED_URL")
	}
	if base == "" {
		base = "http://127.0.0.1:8080"
	}
	return newClient(base, token, 30*time.Minute)
}

func selfTarget() (target, error) {
	path, err := os.Executable()
	if err != nil {
		return target{}, err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return target{}, err
	}
	return target{command: "self-update", out: path, mode: 0755, name: "infrared-" + runtime.GOOS + "-" + runtime.GOARCH}, nil
}

func (c *client) sync(ctx context.Context, t target, interval time.Duration) error {
	return c.watch(ctx, []job{{target: t, interval: interval}}, interval == 0)
}
