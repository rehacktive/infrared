# Infrared

Un binario Go per distribuire file e immagini Docker a macchine Linux e macOS.
Ogni client apre una connessione verso il server e sceglie localmente i componenti da seguire.
Puoi pubblicare le release sul server oppure autorizzare singoli client a inviarle via HTTPS.

## Prova locale

Servono Go 1.24 o successivo e, per le immagini, la CLI Docker con accesso al daemon.
Compila dalla radice del progetto. Per provare il trasferimento usa tre terminali nella stessa directory.

Nel primo terminale pubblica un file e avvia il server.

```sh
go build -o infrared .
export INFRARED_TOKEN=solo-per-prova-locale
echo 'prima build' > /tmp/infrared-demo.txt
./infrared publish -file /tmp/infrared-demo.txt demo@1.0.0
./infrared serve
```

Nel secondo terminale avvia un client che controlla il catalogo ogni cinque secondi.

```sh
export INFRARED_TOKEN=solo-per-prova-locale
./infrared list
./infrared install -out ./demo.txt -interval 5s demo
```

Da un terzo terminale, nella stessa directory, pubblica la seconda versione.

```sh
echo 'seconda build' > /tmp/infrared-demo.txt
./infrared publish -file /tmp/infrared-demo.txt demo@1.1.0
```

Entro il controllo successivo `demo.txt` conterrà la seconda build. Ferma il client con Ctrl+C.
Per ripristinare la prima versione esegui `./infrared install -out ./demo.txt demo@1.0.0`.

## Server e VPS

Compila per la piattaforma di destinazione. Ad esempio, per una VPS Linux x86-64:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o infrared-linux-amd64 .
```

Copia il binario sulla VPS come `/usr/local/bin/infrared`. Per ARM64 usa `GOARCH=arm64`.
Genera un token di lettura con `openssl rand -hex 32`. Imposta lo stesso valore di
`INFRARED_TOKEN` sul server e sui client che scaricano le release.

Sul server, esegui `serve` e `publish` con lo stesso utente e la stessa directory dati.
Il server legge le nuove pubblicazioni senza riavvio. Per l'accesso remoto usa un certificato
valido per il nome DNS del server, con la relativa catena e chiave privata.

```sh
infrared serve -data /srv/infrared -listen :8443 -cert /etc/infrared/fullchain.pem -key /etc/infrared/key.pem
```

Con un reverse proxy HTTPS sulla stessa macchina puoi usare il listener predefinito
`127.0.0.1:8080`. Imposta sulle VPS l'URL esterno e lo stesso token del server.

```sh
export INFRARED_URL=https://infrared.example.org:8443
infrared list
```

Tutti i client con il token possono leggere l'intero catalogo. Limita la scrittura nella
directory dati agli operatori che possono distribuire software alle VPS. Il client verifica
dimensione e SHA-256 rispetto al catalogo ricevuto tramite HTTPS. Il server è la fonte
di fiducia anche per l'autoaggiornamento.

## Push da client autorizzati

Il push remoto è disabilitato per impostazione predefinita. Il server usa
`INFRARED_TOKEN` per il catalogo e i download. Ogni client che pubblica ha un token
distinto e un elenco esplicito di componenti autorizzati. Anche i binari per
l'autoaggiornamento di Infrared richiedono un'autorizzazione esplicita.

Su ogni client che deve pubblicare, esegui `infrared push-token` una volta. Salva
la prima riga (`INFRARED_PUSH_TOKEN=...`) nel file di ambiente privato del client
o tra i segreti della CI. Invia la seconda riga (`token_sha256: ...`) a chi gestisce
il server. Chi possiede il token può pubblicare i componenti autorizzati.

Sul server crea `/etc/infrared/publishers.yaml` e sostituisci i segnaposto con gli
hash corrispondenti. Ogni chiave principale identifica il client nei log. Inserisci
i nomi esatti del catalogo, senza versioni o caratteri jolly.

```yaml
ci-api:
  token_sha256: "<hash-from-ci-api>"
  components: [api-linux-amd64, api-docker-amd64]
ci-web:
  token_sha256: "<hash-from-ci-web>"
  components: [web-docker-amd64]
```

Avvia il server con il file dei permessi e il token di lettura già configurato.

```sh
infrared serve -data /srv/infrared -listen :8443 -cert /etc/infrared/fullchain.pem -key /etc/infrared/key.pem -publishers /etc/infrared/publishers.yaml
```

Sul client `ci-api` carica `INFRARED_PUSH_TOKEN` nell'ambiente e usa uno dei due comandi.

```sh
export INFRARED_URL=https://infrared.example.org:8443
infrared push -file ./dist/api api-linux-amd64@1.2.0
infrared push -image api:1.2.0 api-docker-amd64@1.2.0
```

Il client prepara una copia del file o dell'archivio Docker nella directory temporanea.
Il server verifica dimensione e SHA-256 prima di aggiungere la release al catalogo.
Le versioni esistenti sono immutabili (`409 Conflict`). Il limite predefinito è
10 GiB per invio. Puoi cambiarlo con `-max-push-bytes` su `serve`. Se usi un reverse
proxy, abilita `PUT /v1/files/{name}/{version}` e adegua il limite di caricamento.

Per revocare un client rimuovi la sua voce. Per cambiare token sostituisci l'hash.
Usa `{}` per revocare tutti i client. Il server rilegge il file all'inizio di ogni
push. Se il file diventa invalido, il server rifiuta i nuovi invii e continua a
servire i download. Un token assente o errato restituisce `401`. Un token valido
senza permesso sul componente richiesto restituisce `403`.

## Un agente per macchina

Copia [client.example.yaml](client.example.yaml) in `/etc/infrared/client.yaml` e adattalo
alla VPS. Salva il token in `INFRARED_TOKEN`. Il campo `server` ha la precedenza su
`INFRARED_URL`. Se mancano entrambi, l'agente contatta `http://127.0.0.1:8080`.

```yaml
interval: 5m
builds:
  - name: api-linux-amd64
    out: /opt/api/api
    exec: true
    systemd: api.service
    interval: 1m
images:
  - name: web-docker-amd64
    compose:
      file: /opt/stack/compose.yaml
      service: web
```

Per applicare tutte le voci una sola volta, comprese le azioni di riavvio configurate, esegui
`infrared agent -config /etc/infrared/client.yaml -once`. Il comando termina con errore se
almeno una voce fallisce. Per avviare il controllo continuo usa un solo processo in primo piano.

```sh
infrared agent -config /etc/infrared/client.yaml
```

L'agente legge il file all'avvio e controlla subito tutti i componenti. Condivide il catalogo
tra le voci da controllare insieme. Se una build manca o un download richiede tempo, gli altri
componenti proseguono. L'agente ritenta gli aggiornamenti falliti al controllo successivo.

| Campo | Comportamento |
| --- | --- |
| `name` | Nome univoco nel catalogo, senza `@versione`. |
| `version` | Se omesso segue la versione più alta. Un valore come `1.2.0` mantiene quella versione a ogni controllo, anche per un rollback. |
| `interval` | Intervallo generale di 5 minuti per impostazione predefinita. Ogni voce può indicare una durata positiva come `30s`, `2m` o `1h`. |
| `builds[].out` | File di destinazione obbligatorio. I percorsi relativi nel file YAML partono dalla directory del file stesso. |
| `builds[].exec` | Con `true` installa il file con permessi 0755, altrimenti 0644. |
| `builds[].systemd` | Servizio da riavviare dopo l'installazione. Ometti il campo per installare soltanto la build. |
| `images[].compose` | Specifica `file` e `service` per ricreare il servizio. Ometti la sezione per caricare soltanto l'immagine. Nel servizio usa `image: ${INFRARED_IMAGE}`. |
| `self_update` | Con `true` l'agente segue anche il binario Infrared all'intervallo generale. Il valore predefinito è `false`. |

Il client rifiuta campi sconosciuti, nomi ripetuti, destinazioni duplicate e più immagini
assegnate allo stesso servizio nello stesso file Compose. Dopo una modifica al file YAML
riavvia l'agente. Se usavi i comandi periodici per i singoli componenti, fermali prima
di gestire le stesse destinazioni con l'agente.

## Build

Sul server pubblica un singolo file, ad esempio un eseguibile o un archivio.

```sh
infrared publish -data /srv/infrared -file ./dist/api api-linux-amd64@1.2.0
```

Sulla VPS scegli una versione precisa oppure segui gli aggiornamenti.

```sh
infrared install -exec -out /opt/api/api api-linux-amd64@1.2.0
infrared install -exec -out /opt/api/api -interval 5m api-linux-amd64
```

Le opzioni precedono il nome. Ogni versione `X.Y.Z` è immutabile. Il client sceglie
la versione numericamente più alta, quindi 1.10.0 segue 1.9.0. Per bloccare una versione
o effettuare un rollback, arresta il controllo periodico e specifica `@X.Y.Z`.

Il client verifica il contenuto locale prima di scaricare e sostituisce il file con
una rinomina atomica nella stessa directory. I permessi sono 0644 oppure 0755 con `-exec`.
Gli archivi restano file singoli. Un servizio già in esecuzione usa il nuovo binario al riavvio.

## Immagini Docker

Sul server pubblica un'immagine locale con tag. Scegli un nome di catalogo distinto per
ogni piattaforma e pubblica immagini compatibili con le VPS di destinazione.

```sh
infrared publish -data /srv/infrared -image api:1.2.0 api-docker-amd64@1.2.0
```

Sulla VPS importa l'immagine una volta oppure segui le nuove versioni.

```sh
infrared load api-docker-amd64@1.2.0
infrared load -interval 5m api-docker-amd64
```

Infrared usa `docker image save` e `docker image load`. Il client confronta l'ID del
tag locale con quello pubblicato e usa la directory temporanea per l'archivio.
I container già avviati continuano a usare l'immagine precedente fino alla ricreazione.

## Riavvio automatico per componente

Le opzioni di attivazione si applicano a ciascuna voce YAML o al singolo comando
`install` o `load` della VPS.

### Servizio systemd

```sh
infrared install -exec -out /opt/api/api -systemd api.service -interval 5m api-linux-amd64
```

Dopo aver sostituito il file, Infrared esegue `systemctl restart` sull'unità indicata.
Il servizio deve già esistere. L'utente del client deve poterlo riavviare senza
richieste interattive. Il comando avvia anche un servizio fermo.

### Servizio Docker Compose

Nel file del progetto, ad esempio `/opt/stack/compose.yaml`, usa la variabile
`INFRARED_IMAGE` per il servizio da aggiornare. Infrared le assegna il riferimento
completo pubblicato sul server, ad esempio `api:1.2.0`, durante i comandi Compose.

```yaml
services:
  api:
    image: ${INFRARED_IMAGE:?Imposta INFRARED_IMAGE}
```

```sh
infrared load -compose-file /opt/stack/compose.yaml -compose-service api -interval 5m api-docker-amd64
```

Il client controlla l'ID dell'immagine caricata e verifica con `docker compose config`
che il servizio usi quel tag. Poi esegue `up -d --no-deps --force-recreate --no-build --pull never api`.
Compose può anche creare il servizio al primo avvio. Per i comandi Compose manuali
imposta `INFRARED_IMAGE` nella shell o nel file `.env` del progetto.

### Controlli e nuovi tentativi

L'azione scatta alla prima installazione, a ogni sostituzione effettiva e al rollback.
Se il file o l'immagine sono già presenti, il client salta l'azione, salvo un tentativo
precedente fallito. Se l'attivazione fallisce, il client conserva l'aggiornamento e
registra il suo SHA-256 nella cache dell'utente sotto `infrared/`. Con `-interval`
riprova al controllo successivo. In modalità singola restituisce un errore e puoi
ripetere lo stesso comando con lo stesso utente e la stessa cache.

## Aggiornamento di Infrared

Il nome riservato per convenzione è `infrared-GOOS-GOARCH`. Compila dalla radice
del modulo con `go build .` oppure con il comando di compilazione per Linux qui sopra.
Sul server pubblica il binario per ciascuna piattaforma.

```sh
infrared publish -data /srv/infrared -file ./infrared-linux-amd64 infrared-linux-amd64@1.1.0
```

Per aggiornare l'agente imposta `self_update: true` nel file YAML. Dopo la sostituzione
del binario l'agente attende i lavori in corso e si riavvia con gli stessi argomenti.
Con `-once` termina dopo l'installazione. Per aggiornare manualmente il client puoi
eseguire `infrared self-update`. L'utente deve poter
scrivere nella directory del binario. Il comando controlla il percorso del programma
nei metadati Go, sistema e architettura, sostituisce il file e, in modalità periodica,
riesegue il processo di aggiornamento. Gli altri processi Infrared useranno la nuova
versione al loro prossimo avvio. Il confronto con la release più alta si basa sul
contenuto del binario locale. Pubblica prima la versione in uso per evitare di
tornare a una build più vecchia presente sul server.

## Esecuzione continua con systemd

Crea una sola unità `/etc/systemd/system/infrared-agent.service` per la VPS. L'utente
`infrared` deve poter scrivere nelle destinazioni delle build, riavviare i servizi
selezionati e accedere a Docker e ai file Compose per le immagini configurate.

```ini
[Unit]
Description=Infrared - aggiornamento di build e immagini
After=network-online.target
Wants=network-online.target

[Service]
User=infrared
CacheDirectory=infrared
Environment=XDG_CACHE_HOME=/var/cache
EnvironmentFile=/etc/infrared/client.env
ExecStart=/usr/local/bin/infrared agent -config /etc/infrared/client.yaml
Restart=on-failure
RestartSec=15s

[Install]
WantedBy=multi-user.target
```

In `/etc/infrared/client.env` imposta `INFRARED_TOKEN=valore` con permessi 0600.
Con il binario e il file YAML già installati, avvia il servizio e controlla i log.

```sh
systemctl daemon-reload
systemctl enable --now infrared-agent.service
journalctl -u infrared-agent.service -f
```

Dopo aver modificato il file YAML, esegui `systemctl restart infrared-agent.service`.

## Verifica

```sh
go test -race ./...
go vet ./...
```

I test usano server temporanei su localhost e directory isolate. Coprono autenticazione,
versionamento, scritture interrotte, installazioni ripetute, rollback, download corrotti,
controllo periodico, validazione YAML, aggiornamenti simultanei, errori parziali,
riavvii selettivi e rifiuto di un autoaggiornamento non valido.
