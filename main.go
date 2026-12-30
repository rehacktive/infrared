package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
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

const usage = `Infrared • distribuzione di build, configurazioni, credenziali cifrate e immagini Docker

  infrared publish [-data DIR] [-s3-bucket BUCKET] [-s3-prefix PREFIX] (-file FILE | -secret FILE [-password] | -image REPO:TAG) NOME@X.Y.Z
  infrared push (-file FILE | -secret FILE [-password] | -image REPO:TAG) NOME@X.Y.Z
  infrared download -out FILE NOME[@X.Y.Z]
  infrared client-token
  infrared serve [-data DIR] [-s3-bucket BUCKET] [-s3-prefix PREFIX] [-listen HOST:PORT] [-cert FILE -key FILE] [-db FILE] [-web | -admin-api] [-max-push-bytes N]
  infrared list
  infrared agent [-poll 30s] [-once]
  infrared install -out FILE [-exec] [-systemd UNIT] [-interval 5m] NOME[@X.Y.Z]
  infrared load [-compose-file FILE -compose-service SERVIZIO] [-interval 5m] NOME[@X.Y.Z]
  infrared self-update [-interval 5m]

Per S3 usa -s3-region o AWS_REGION. Per endpoint compatibili usa -s3-endpoint URL e -s3-path-style.
Con -web o -admin-api imposta INFRARED_ADMIN_TOKEN sul server. Il database predefinito è DATA/infrared.db.
Imposta INFRARED_URL e INFRARED_TOKEN sul client. INFRARED_PUSH_TOKEN ha precedenza per il push.
agent resta attivo salvo -once. Gli altri comandi senza -interval effettuano un solo controllo.
Al primo avvio agent genera la chiave age e registra la chiave pubblica sul server.
INFRARED_AGE_KEY_FILE indica il file privato. Per impostazione predefinita usa /etc/infrared/age.key se presente
o se avviato come root, altrimenti la directory di configurazione dell'utente in infrared/age.key.`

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
		var options s3Options
		if command == "publish" {
			options.flags(flags)
			flags.StringVar(&data, "data", "./data", "directory delle release")
		}
		file := flags.String("file", "", "file da pubblicare")
		secret := flags.String("secret", "", "file già cifrato con age in formato binario")
		password := flags.Bool("password", false, "cifra localmente -secret FILE con una password chiesta al terminale")
		image := flags.String("image", "", "immagine Docker locale con tag")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		name, version, _ := strings.Cut(flags.Arg(0), "@")
		if *password && *secret == "" {
			return errors.New("-password richiede -secret FILE")
		}
		if *secret != "" {
			if *file != "" {
				return errors.New("scegli -secret oppure -file")
			}
			*file = *secret
		}
		if flags.NArg() != 1 || (*file == "") == (*image == "") || !validName.MatchString(name) || !validVersion.MatchString(version) {
			return fmt.Errorf("uso: infrared %s (-file FILE | -secret FILE [-password] | -image REPO:TAG) NOME@X.Y.Z", command)
		}
		bucket, err := options.open(ctx)
		if err != nil {
			return err
		}
		var remote *client
		if command == "push" {
			remote, err = pushClient()
			if err != nil {
				return err
			}
		}
		if remote != nil || bucket != nil {
			// Snapshot the content with the same metadata and digest as a local publication.
			data, err = os.MkdirTemp("", "infrared-push-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(data)
		}
		s := store(data)
		r := release{Name: name, Version: version, Image: *image, Secret: *secret != "", PasswordProtected: *password}
		if *image != "" {
			r, err = s.publishImage(ctx, r)
		} else {
			f, openErr := os.Open(*file)
			if openErr != nil {
				return openErr
			}
			defer f.Close()
			if *password {
				pass, promptErr := promptPassword(true)
				if promptErr != nil {
					return promptErr
				}
				r, err = s.publishPassword(r, f, pass)
			} else {
				r, err = s.publishFile(r, f, nil)
			}
		}
		if err != nil {
			return err
		}
		if bucket != nil {
			if err := bucket.publish(ctx, s, r); err != nil {
				return err
			}
		} else if remote != nil {
			if err := remote.push(ctx, s, r); err != nil {
				return err
			}
		}
		fmt.Printf("%s@%s pubblicata  %s\n", r.Name, r.Version, r.SHA256)
		return nil
	case "serve":
		var options s3Options
		options.flags(flags)
		data := flags.String("data", "./data", "directory locale dei dati e delle release su disco")
		addr := flags.String("listen", "127.0.0.1:8080", "indirizzo di ascolto")
		cert := flags.String("cert", "", "certificato TLS")
		key := flags.String("key", "", "chiave TLS")
		var policy accessPolicy
		flags.BoolVar(&policy.web, "web", false, "abilita console e API amministrative con INFRARED_ADMIN_TOKEN")
		adminAPI := flags.Bool("admin-api", false, "abilita solo le API amministrative")
		dbPath := flags.String("db", "", "database SQLite (default: DIR/infrared.db nella directory -data)")
		flags.Int64Var(&policy.maxBytes, "max-push-bytes", 10<<30, "dimensione massima di ogni push in byte")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("argomenti inattesi per serve")
		}
		if policy.web || *adminAPI {
			admin := os.Getenv("INFRARED_ADMIN_TOKEN")
			if !validDigest.MatchString(admin) {
				return errors.New("imposta INFRARED_ADMIN_TOKEN (64 cifre esadecimali minuscole)")
			}
			policy.adminHash = tokenHash(admin)
		}
		if *dbPath == "" {
			*dbPath = filepath.Join(*data, "infrared.db")
		}
		bucket, err := options.open(ctx)
		if err != nil {
			return err
		}
		policy.s3 = bucket
		db, err := openDatabase(*dbPath)
		if err != nil {
			return err
		}
		defer db.Close()
		policy.db = db
		return store(*data).serve(ctx, *addr, *cert, *key, policy)
	case "agent":
		poll := flags.Duration("poll", 30*time.Second, "frequenza di lettura del piano via API")
		once := flags.Bool("once", false, "applica il piano una sola volta")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *poll <= 0 || flags.NArg() != 0 {
			return errors.New("uso: infrared agent [-poll 30s] [-once]")
		}
		c, err := configuredClient("")
		if err != nil {
			return err
		}
		return c.runAgent(ctx, *poll, *once)
	case "download":
		out := flags.String("out", "", "file di destinazione del Secret con password")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		name, version, pinned := strings.Cut(flags.Arg(0), "@")
		if flags.NArg() != 1 || *out == "" || !validName.MatchString(name) || (pinned && !validVersion.MatchString(version)) {
			return errors.New("uso: infrared download -out FILE NOME[@X.Y.Z]")
		}
		c, err := configuredClient("")
		if err != nil {
			return err
		}
		all, err := c.list(ctx)
		if err != nil {
			return err
		}
		r, err := resolve(all, name, version)
		if err != nil {
			return err
		}
		if !r.PasswordProtected {
			return errors.New("download richiede un Secret con password. Per i Secret con chiave VPS usa install")
		}
		pass, err := promptPassword(false)
		if err != nil {
			return err
		}
		return c.downloadPassword(ctx, r, *out, pass)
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
		if !strings.HasPrefix(item, "INFRARED_TOKEN=") && !strings.HasPrefix(item, "INFRARED_PUSH_TOKEN=") && !strings.HasPrefix(item, "INFRARED_ADMIN_TOKEN=") && !strings.HasPrefix(item, "INFRARED_AGE_KEY_FILE=") {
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
	return c.watch(ctx, []job{{target: t, interval: interval}}, interval == 0, nil)
}
