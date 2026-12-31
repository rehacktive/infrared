package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"infrared/internal/agent"
	"infrared/internal/protocol"
	"infrared/internal/storage"
)

const usage = `Infrared • distribuzione di build, configurazioni, credenziali cifrate e immagini Docker

  infrared publish [-data DIR] [-db FILE] [-s3-bucket BUCKET] [-s3-prefix PREFIX] (-file FILE | -secret FILE [-password] | -image REPO:TAG) NOME@X.Y.Z
  infrared migrate-s3 [-data DIR] [-db FILE] [-s3-bucket BUCKET] [-s3-prefix PREFIX] [-dry-run]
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

// Run dispatches a single CLI invocation. args excludes the executable name.
func Run(ctx context.Context, args []string) error {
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
	case "migrate-s3":
		var options storage.S3Options
		options.Flags(flags)
		data := flags.String("data", "./data", "directory delle release locali")
		dbPath := flags.String("db", "", "database SQLite della console")
		dry := flags.Bool("dry-run", false, "controlla origine e destinazione senza scrivere su S3")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return errors.New("uso: infrared migrate-s3 [-data DIR] [-db FILE] [-s3-bucket BUCKET] [-s3-prefix PREFIX] [-dry-run]")
		}
		if options == (storage.S3Options{}) {
			settings, err := storage.CLISettings(ctx, *data, *dbPath)
			if err != nil {
				return err
			}
			options = settings.S3
			if options.Bucket == "" {
				return errors.New("configura S3 in Impostazioni oppure indica -s3-bucket")
			}
		}
		bucket, err := options.Open(ctx)
		if err != nil {
			return err
		}
		return bucket.Migrate(ctx, storage.Disk(*data), *dry, os.Stdout)
	case "publish", "push":
		var data, dbPath string
		var options storage.S3Options
		if command == "publish" {
			options.Flags(flags)
			flags.StringVar(&dbPath, "db", "", "database SQLite della console")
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
		if flags.NArg() != 1 || (*file == "") == (*image == "") || !protocol.ValidName.MatchString(name) || !protocol.ValidVersion.MatchString(version) {
			return fmt.Errorf("uso: infrared %s (-file FILE | -secret FILE [-password] | -image REPO:TAG) NOME@X.Y.Z", command)
		}
		if command == "publish" && options == (storage.S3Options{}) {
			settings, err := storage.CLISettings(ctx, data, dbPath)
			if err != nil {
				return err
			}
			options = settings.Active
		}
		bucket, err := options.Open(ctx)
		if err != nil {
			return err
		}
		var remote *agent.Client
		if command == "push" {
			remote, err = agent.PushClient()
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
		s := storage.Disk(data)
		r := protocol.Release{Name: name, Version: version, Image: *image, Secret: *secret != "", PasswordProtected: *password}
		if *image != "" {
			r, err = publishImage(ctx, s, r)
		} else {
			f, openErr := os.Open(*file)
			if openErr != nil {
				return openErr
			}
			defer f.Close()
			if *password {
				pass, promptErr := agent.PromptPassword(true)
				if promptErr != nil {
					return promptErr
				}
				r, err = s.PublishPassword(r, f, pass)
			} else {
				r, err = s.PublishFile(r, f, nil)
			}
		}
		if err != nil {
			return err
		}
		if bucket != nil {
			if err := bucket.Publish(ctx, s, r); err != nil {
				return err
			}
		} else if remote != nil {
			if err := remote.Push(ctx, s.Path(r.Name, r.Version), r); err != nil {
				return err
			}
		}
		fmt.Printf("%s@%s pubblicata  %s\n", r.Name, r.Version, r.SHA256)
		return nil
	case "serve":
		var options storage.S3Options
		options.Flags(flags)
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
			if !protocol.ValidDigest.MatchString(admin) {
				return errors.New("imposta INFRARED_ADMIN_TOKEN (64 cifre esadecimali minuscole)")
			}
			policy.adminHash = protocol.TokenHash(admin)
		}
		if *dbPath == "" {
			*dbPath = filepath.Join(*data, "infrared.db")
		}
		bucket, err := options.Open(ctx)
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
		policy.lifetime = ctx
		return serve(ctx, storage.Disk(*data), *addr, *cert, *key, policy)
	case "agent":
		poll := flags.Duration("poll", 30*time.Second, "frequenza di lettura del piano via API")
		once := flags.Bool("once", false, "applica il piano una sola volta")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *poll <= 0 || flags.NArg() != 0 {
			return errors.New("uso: infrared agent [-poll 30s] [-once]")
		}
		c, err := agent.ConfiguredClient("")
		if err != nil {
			return err
		}
		return c.RunAgent(ctx, *poll, *once)
	case "download":
		out := flags.String("out", "", "file di destinazione del Secret con password")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		name, version, pinned := strings.Cut(flags.Arg(0), "@")
		if flags.NArg() != 1 || *out == "" || !protocol.ValidName.MatchString(name) || (pinned && !protocol.ValidVersion.MatchString(version)) {
			return errors.New("uso: infrared download -out FILE NOME[@X.Y.Z]")
		}
		c, err := agent.ConfiguredClient("")
		if err != nil {
			return err
		}
		all, err := c.List(ctx)
		if err != nil {
			return err
		}
		r, err := protocol.Resolve(all, name, version)
		if err != nil {
			return err
		}
		if !r.PasswordProtected {
			return errors.New("download richiede un Secret con password. Per i Secret con chiave VPS usa install")
		}
		pass, err := agent.PromptPassword(false)
		if err != nil {
			return err
		}
		return c.DownloadPassword(ctx, r, *out, pass)
	case "list", "install", "load", "self-update":
		return agent.RunCommand(ctx, command, flags, args[1:])
	default:
		return fmt.Errorf("comando sconosciuto %q\n%s", command, usage)
	}
}
