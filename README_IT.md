# Infrared

[English](README.md)

Infrared distribuisce build, configurazioni, segreti cifrati e immagini Docker
su Linux e macOS con un unico binario Go.
La console web e gli agenti usano le API del server. SQLite conserva client, hash
dei token, permessi e piani operativi. Puoi salvare le release sul disco locale
con `-data` oppure in un bucket S3 privato da **Impostazioni → Archiviazione**.

## Prova locale

Serve Go 1.24 o successivo. Per le immagini servono anche Docker CLI e il demone Docker.
In un terminale compila il binario e avvia il server. Il comando stampa il token
amministratore di prova, da tenere privato.

```sh
go build -o infrared .
export INFRARED_ADMIN_TOKEN="$(openssl rand -hex 32)"
printf '%s\n' "$INFRARED_ADMIN_TOKEN"
echo 'demo' > /tmp/infrared-demo.txt
./infrared publish -file /tmp/infrared-demo.txt demo@1.0.0
./infrared serve -web
```

Apri [la console](http://127.0.0.1:8080/admin/) e accedi con il token appena generato.
Usa il selettore in alto a destra per passare da **Italiano** a **English**.
Il browser ricorda la scelta. Le schermate mostrano dati di esempio.

1. Premi **Nuovo client**, scegli un nome come `vps-milano` e abilita la lettura di `demo`.

   ![Nuovo client vps-milano con la sola lettura abilitata per il file demo](docs/screenshots/it/permissions.png)

2. In **Piano agente**, premi **File**, scegli `demo` e inserisci `/tmp/infrared-installed.txt` come destinazione.

   ![Piano agente del componente demo con il file di destinazione e l’intervallo predefinito di cinque minuti](docs/screenshots/it/agent-plan.png)

3. Premi **Crea client**. Copia il token del client, visibile solo in questo momento.
4. In un secondo terminale sostituisci `<client-token>` con il token del client.

```sh
export INFRARED_URL=http://127.0.0.1:8080
export INFRARED_TOKEN='<client-token>'
./infrared agent -once
cat /tmp/infrared-installed.txt
./infrared agent
```

`-once` applica il piano una sola volta e restituisce un errore se un'operazione fallisce.
Senza il flag, un solo processo gestisce tutti i componenti. Usa Ctrl+C per fermarlo.

## Server e accesso remoto

Il primo avvio crea `./data/infrared.db` con permessi 0600. Usa `-db FILE` per scegliere
un'altra posizione. Mantieni il database e le release su volumi persistenti, con accesso
limitato all'utente del server. Per una copia a server fermo salva entrambi.

Imposta sul server un `INFRARED_ADMIN_TOKEN` stabile e dedicato di 64 cifre esadecimali
minuscole. Conservalo in un gestore di segreti. `-web` abilita la console e le API
amministrative. `-admin-api` abilita solo queste API. Senza entrambi, le API dei client
restano disponibili con i permessi già presenti in SQLite.

Per ascoltare fuori da localhost servono HTTPS e un certificato valido. In alternativa
usa un reverse proxy HTTPS davanti a `127.0.0.1:8080`. Limita l'accesso a `/admin/`.
Chi amministra il server decide quali file installare e quali servizi riavviare sulle
VPS. Esegui gli agenti con i soli privilegi necessari.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o infrared-linux-amd64 .
infrared serve -web -data /srv/infrared -listen :8443 -cert /etc/infrared/fullchain.pem -key /etc/infrared/key.pem
```

### Salvare le release su S3

Infrared parte con il disco locale e `./data` come directory predefinita. Con
`INFRARED_ADMIN_TOKEN` già impostato, avvia la console dalla directory di Infrared.

```sh
infrared serve -web
```

1. In **Impostazioni → Archiviazione**, scegli **Amazon S3** e inserisci il nome
   di un bucket privato esistente e la regione. In **Opzioni avanzate** puoi impostare
   prefisso, endpoint e indirizzamento *path-style* per un provider compatibile.
2. In [Credenziali S3](#configurare-le-credenziali-s3-dalla-console) scegli le chiavi da usare. Premi **Salva e verifica connessione**. Il server salva la destinazione in SQLite,
   controlla l’accesso al bucket e confronta le versioni dell’archivio attivo con gli oggetti presenti.
   Se ci sono errori o conflitti, controlla le versioni elencate e i log del server.

   ![Verifica del bucket con otto versioni da copiare e disco locale ancora attivo](docs/screenshots/it/storage.png)

3. Se ci sono versioni da copiare, premi **Avvia migrazione**. La copia continua
   anche se chiudi la pagina. Puoi seguirla tornando in **Impostazioni**.
4. Quando tutte le versioni risultano verificate, premi **Attiva archivio** e conferma.
   Durante la verifica finale il server sospende caricamenti ed eliminazioni, mentre
   i download continuano. Se rileva nuove versioni nell’archivio attivo, le mostra tra
   quelle da copiare. Ripeti la migrazione prima di attivare la destinazione.

#### Migrare da S3 al disco o a un altro bucket

La console usa come **origine** l’archivio attivo mostrato nella scheda di destra.
La destinazione viene salvata separatamente in SQLite. In **Impostazioni → Archiviazione**
puoi scegliere una delle due destinazioni.

- **Disco locale** ripristina le release nella directory `-data` del server. Premi
  **Confronta con il disco locale** per individuare le versioni mancanti, comprese
  quelle pubblicate quando S3 era già attivo.
- **Amazon S3** permette di scegliere un altro bucket o prefisso. Inserisci i dati
  della destinazione e premi **Salva e verifica connessione**. Puoi usare credenziali
  ed endpoint distinti per i due bucket. Il server trasferisce una versione alla
  volta e usa in `TMPDIR` lo spazio per il singolo file da copiare.

![Confronto fra il bucket S3 attivo e il nuovo bucket, con otto versioni da copiare](docs/screenshots/it/transfer.png)

Premi **Avvia migrazione** per copiare le versioni mancanti. Infrared conserva i
contenuti, il JSON originale della release, il tipo del componente e i dati delle
immagini Docker. I Secret vengono copiati nella forma cifrata originale. La verifica
confronta dimensione, SHA-256 e metadati per ogni nome e versione. Puoi ripetere
l’operazione dopo un’interruzione. Infrared verifica le copie già presenti e
segnala i conflitti senza sovrascriverle.

Premi **Attiva archivio** dopo la verifica di tutte le versioni. Il catalogo di
destinazione include anche le versioni che conteneva già. La copia di origine resta
disponibile. Il cambio di archivio riguarda tutti i client in tempo reale. Per
versioni si intendono le release Infrared identificate da `nome@X.Y.Z`. La cronologia
interna del provider S3, i permessi e la configurazione del bucket restano sul provider.
SQLite conserva client, piani e stato sul server.

#### Configurare le credenziali S3 dalla console

In **Impostazioni → Archiviazione → Amazon S3**, apri **Credenziali S3** e scegli
**Inserisci nuove chiavi**. Inserisci **Access Key ID** e **Secret Access Key**.
Per le credenziali temporanee aggiungi anche **Session Token**. Alla scadenza
sostituisci le credenziali dalla stessa pagina. Il server può usare queste chiavi
anche senza variabili AWS.

![Campi per inserire le chiavi S3 e il token di sessione opzionale](docs/screenshots/it/storage-keys.png)

Premi **Salva e verifica connessione**. La console svuota i campi e mostra
**Chiavi salvate**. Puoi riutilizzarle per lo stesso endpoint oppure selezionare
**Inserisci nuove chiavi** per sostituirle. Dopo la verifica, premi **Attiva archivio**
per usare le nuove chiavi. Fino a quel momento l’archivio attivo usa le credenziali
precedenti. Se cambi endpoint, inserisci di nuovo le chiavi per il nuovo servizio.

Infrared cifra le credenziali in SQLite con age. Al primo salvataggio genera
automaticamente una chiave privata accanto al database, per esempio
`./data/infrared.db.s3.key`. Conserva una copia protetta di questo file insieme
al backup del database. Il file richiede permessi `0600` o `0400`. La console
e le API indicano se sono presenti chiavi salvate. I comandi che leggono le
impostazioni SQLite devono poter leggere anche il file della chiave.

Con **Credenziali del server** Infrared usa il ruolo IAM, il profilo AWS o le
variabili d’ambiente. Anche i comandi con flag S3 espliciti usano la configurazione
dell’[SDK AWS per Go](https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-gosdk.html).
Gli agenti continuano a usare i token Infrared.

#### Riutilizzare le impostazioni dalla CLI

Dopo aver salvato la destinazione puoi verificare o avviare la copia anche da shell.
`migrate-s3` legge il bucket salvato per la migrazione. `serve` e `publish` usano
l'archivio attivo. Attiva S3 dalla console dopo la verifica.

```sh
infrared migrate-s3 -dry-run
infrared migrate-s3
infrared publish -file ./dist/api api-linux-amd64@1.2.0
```

Usa la stessa directory di lavoro del server oppure specifica `-data` e l'eventuale
`-db` personalizzato. I flag S3 espliciti hanno precedenza per il singolo comando.
Se avvii già il server con `-s3-bucket`, puoi premere **Salva configurazione attiva**
per importare i valori in SQLite. Al prossimo avvio ometti i flag S3 per gestirli
dalla console.

#### Configurazione esplicita per script e CI

```sh
export AWS_REGION=eu-west-1
infrared serve -web -data /srv/infrared -s3-bucket esempio-infrared -s3-prefix prod
```

Dalla console e con `infrared push` carica i file come prima. Il server controlla
i permessi e trasferisce i dati da e verso S3. Gli agenti usano solo il token
Infrared. Per pubblicare direttamente nel bucket, usa gli stessi parametri S3
su una macchina con accesso al bucket.

```sh
infrared publish -s3-bucket esempio-infrared -s3-prefix prod -file ./dist/api api-linux-amd64@1.2.0
```

Per un servizio compatibile aggiungi `-s3-endpoint https://s3.example.org`
e, se il provider mette il nome del bucket nel percorso, `-s3-path-style`.
Usa `-s3-region` per specificare la regione esplicitamente. L'endpoint accetta
HTTP su localhost e richiede HTTPS per gli host remoti. Il servizio deve supportare
le [scritture condizionali](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html)
anche al completamento di un caricamento multipart, e le eliminazioni con `If-Match`.

- Concedi `s3:ListBucket` sul bucket e `s3:GetObject`, `s3:PutObject`,
  `s3:DeleteObject` e `s3:AbortMultipartUpload` sugli oggetti del prefisso.
- Il file dell'esempio si trova in `prod/api-linux-amd64/1.2.0/blob`.
  I metadati della release sono inclusi nell'oggetto. Conserva anche
  `prod/api-linux-amd64/.infrared-type`, che mantiene il tipo del componente
  dopo l'eliminazione delle versioni. Per i Secret il contenuto è già cifrato.
- SQLite resta in `-data` o nel percorso `-db`. Per il backup salva sia il database
  sia il prefisso S3 con i metadati. Durante il caricamento il server usa una copia
  temporanea per verificare il file. Dimensiona `TMPDIR` per gli invii simultanei.
- Ogni avvio usa un solo archivio. Abilitando S3, il catalogo mostra le versioni
  del prefisso scelto. Le release già sul disco restano nella directory originale.

#### Migrare tutte le release dal disco a S3

Indica con `-data` la directory che contiene le cartelle dei componenti. Usa lo
stesso bucket, prefisso e regione che passerai a `serve`. Sospendi pubblicazioni
ed eliminazioni durante la copia per mantenere stabile il catalogo.

```sh
export AWS_REGION=eu-west-1
infrared migrate-s3 -data /srv/infrared -s3-bucket esempio-infrared -s3-prefix prod -dry-run
infrared migrate-s3 -data /srv/infrared -s3-bucket esempio-infrared -s3-prefix prod
```

Con `-dry-run` Infrared controlla le release locali e confronta quelle già presenti
su S3. Togliendo il flag copia tutte le versioni mancanti. Per ciascuna conserva
il file originale e i metadati di `release.json`, inclusi SHA-256, dimensione,
tag e ID Docker, tipo di Secret e protezione con password. I Secret restano cifrati
con le password o le chiavi dei destinatari originali.

Il comando verifica dimensione e SHA-256 in locale e rilegge gli oggetti da S3
per controllarne contenuto e metadati. Anche la simulazione scarica gli oggetti
già presenti per verificarli. Puoi interrompere il trasferimento e rilanciare lo
stesso comando. Infrared salta le release identiche e segnala i conflitti per nome
e versione, conservando entrambe le copie. Prosegue con le altre versioni e termina
con codice di errore se una verifica o una copia fallisce.

Se usi solo i flag, dopo un riepilogo con zero errori riavvia `infrared serve` con i parametri S3 usati
per la migrazione. Mantieni i percorsi originali di `-data` e dell'eventuale `-db`
per riutilizzare SQLite. La copia locale delle release resta disponibile su disco.

## Permessi e piano agente

- **Permessi** assegna lettura e scrittura per nome di componente. Puoi inserire il
  nome prima della pubblicazione. Serve almeno un permesso. La scrittura consente
  il push di nuove versioni, la lettura abilita catalogo e download. Un client di CI
  può avere solo scrittura e un piano vuoto.
- **Piano agente** configura i file e le immagini da seguire tra i componenti leggibili.
  Specifica percorsi assoluti sulla VPS. Lascia vuota la versione per seguire la più
  recente oppure scegli una release suggerita o digita `X.Y.Z` per fissarla.
  Ogni voce può modificare l'intervallo generale di 5 minuti e configurare un riavvio.
- **Salva modifiche** aggiorna SQLite in una transazione. I permessi valgono dalla
  richiesta successiva. **Revoca** rimuove il client. **Rigenera token** rende
  inutilizzabile quello precedente. Aggiorna la variabile sulla VPS e riavvia l'agente.
- Sulla VPS imposta `INFRARED_URL=https://infrared.example.org:8443` e
  `INFRARED_TOKEN`, poi esegui `infrared agent`. L'agente legge il piano all'avvio
  e ogni 30 secondi, configurabili con `-poll 15s`. Un piano invariato mantiene le
  scadenze dei singoli componenti. Se cambiano solo le versioni, l'agente mantiene
  i lavori in corso e gli intervalli degli altri componenti. Per le altre modifiche
  riavvia i lavori. Se il piano è vuoto o non raggiungibile sospende gli
  aggiornamenti e continua a interrogare il server. I file installati rimangono sulla VPS.

## Stato dei client

Seleziona un client e apri **Stato**. La console aggiorna i dati ogni 15 secondi
senza modificare il piano in corso di editing. L'ultimo contatto è l'ora in cui il
server ha ricevuto una richiesta autenticata, anche da un comando singolo o da CI.
Un client è **Online** per tre intervalli di polling dall'ultimo contatto, con una
soglia minima di 90 secondi. Poi risulta **Offline**. **Mai connesso** indica
che il server non ha ancora registrato richieste per quel client.

La colonna **Installata** mostra l'ultima versione confermata dopo il controllo
del file o dell'immagine Docker. Un download fallito mantiene la versione
precedente. Se fallisce il riavvio di systemd o la ricreazione con Compose,
vedrai la versione installata e l'errore di attivazione. Lo storico conserva
gli ultimi 20 errori per client, anche dopo un tentativo riuscito.

![Stato di vps-milano con ultimo contatto, versioni installate della build e dell’immagine Docker e un precedente errore di Compose](docs/screenshots/it/status.png)

Aggiorna e riavvia sia il server sia gli agenti. SQLite aggiunge le tabelle al
primo avvio. I client precedenti aggiornano l'ultimo contatto ma non inviano
versioni ed errori. Se un rapporto non raggiunge il server, resta disponibile
solo il log locale. La revoca elimina anche lo storico del client.

### Aggiornare subito un file o un'immagine e fare rollback

In **Client → Stato**, premi **Aggiorna ora** sulla riga del componente.
In **Versione da installare** trovi le release compatibili pubblicate sul server.
La selezione iniziale rispecchia il piano salvato.

- Per tornare, ad esempio, dalla `2.0.0` alla `1.0.0`, seleziona `1.0.0`,
  verifica client e versioni e premi **Conferma rollback**.
- Una versione numerata resta fissa per quel componente su quel client, anche se
  scegli la più recente. I controlli periodici continuano a verificare quella versione.
- Per riprendere gli aggiornamenti automatici scegli **Segui l’ultima versione**
  e premi **Salva e aggiorna**.

![Conferma del rollback di api-linux su vps-milano dalla 2.0.0 alla 1.0.0 con riavvio di api.service](docs/screenshots/it/rollback.png)

Il server salva il piano e la richiesta in una transazione. La scelta resta
valida anche se la richiesta immediata scade o l'installazione fallisce.
L'agente applica le regole systemd o Docker Compose del componente. Il rollback
riguarda il file o l'immagine e lascia invariati i dati applicativi.

La riga mostra l'avanzamento e l'esito. Le richieste duplicate vengono accorpate.
Se l'agente è offline, la richiesta resta in coda per 10 minuti. Per riceverla
occorre eseguire `infrared agent` in modalità continua, senza `-once`. L'agente
apre una richiesta HTTP in uscita e la rinnova ogni 25 secondi. Sulla VPS non
servono porte in ingresso. Se usi un reverse proxy, imposta un timeout di lettura
superiore a 25 secondi.

## File e versioni

Apri **File e versioni** accanto a **Client**. Il catalogo mostra inizialmente
l’ultima versione di ciascun componente. Premi **Versioni precedenti** sul componente
che ti interessa per espandere lo storico, poi **Nascondi precedenti** per richiuderlo.
I totali includono tutte le versioni che corrispondono ai filtri.
Cerca per nome, versione, tag Docker o SHA-256. Da **Dettagli**
puoi copiare il digest e vedere quali piani richiedono la versione. Il catalogo
mostra le release sul server. Lo stato di installazione sulle VPS può differire.

![Catalogo con il file api-linux, l’immagine web-docker e il Secret api-prod-token](docs/screenshots/it/catalog.png)

Usa **Carica file** o **Nuova versione** per pubblicare un file. Per le immagini
usa `infrared push -image`. Puoi scaricare ogni file e ogni archivio Docker.
Il cestino elimina definitivamente solo la versione confermata, senza modificare
i piani. Prima di procedere controlla i piani con versione fissa. Se elimini la
release più recente, gli agenti che seguono gli aggiornamenti potrebbero tornare
alla versione precedente. Se vuoi conservare il file, scaricalo prima di eliminarlo.

### Configurazioni e Secret

Aggiorna server e agenti prima di usare **Secret**. Seleziona il tipo alla prima
pubblicazione. I file ordinari possono contenere testo in chiaro e hanno permessi
`0644` predefiniti. Usa HTTPS per i trasferimenti remoti.

Per distribuire una configurazione come `app.yaml`, scegli **Carica file → File**
e chiama il componente `api-config`. Abilita la lettura sul client e seleziona
**Piano agente → File**. Imposta la destinazione `/etc/api/app.yaml` e lascia
disattivata l’opzione **Eseguibile**. Per riavviare il servizio dopo ogni modifica,
inserisci `api.service` nel campo systemd.

Per token, chiavi API e configurazioni con credenziali scegli una delle due modalità
**Secret**. Il browser o la CLI cifra il file con [age](https://github.com/FiloSottile/age)
prima dell’invio. Il server conserva il file cifrato. Il nome del componente resta
vincolato alla modalità scelta per tutte le versioni. Per cambiare modalità usa un altro nome.

#### Secret con password per download manuali

In **File e versioni → Carica file** scegli **Secret · Password**. Seleziona un file
in chiaro, assegna un nome e una versione, inserisci una password lunga e unica,
confermala e premi **Pubblica**. Il browser esegue la cifratura in locale. Per la
cifratura nella console usa HTTPS o localhost.

![Pubblicazione di un Secret con password e conferma](docs/screenshots/it/password.png)

Per recuperare il file, premi l’icona di download della versione che ti interessa,
inserisci la password di quella versione e scegli **Decifra e scarica**. Il browser
salva il contenuto in chiaro dopo la verifica di integrità. Proteggi la cartella
di download. Condividi la password tramite un canale separato.

![Conferma della password per decifrare e scaricare il file nel browser](docs/screenshots/it/decrypt.png)

Dalla CLI, usa un token con permesso di scrittura per il push e uno con permesso di
lettura per il download. I comandi chiedono la password nel terminale senza mostrarla.
Il caricamento chiede anche la conferma.

```sh
infrared push -secret token.txt -password support-token@1.0.0
infrared download -out ./token.txt support-token@1.0.0
```

Ometti `@1.0.0` per scaricare l’ultima versione. La CLI salva il file con permessi
`0600` e preserva la destinazione in caso di password errata o file danneggiato.
Per pubblicare sul server usa `infrared publish -data /srv/infrared -secret token.txt -password support-token@1.0.0`.

La console e la CLI usano il formato age binario con scrypt. La password resta sul
dispositivo dell’utente. Se la perdi, Infrared non può recuperarla. Il permesso
di lettura autorizza a scaricare il file cifrato. Il Secret con password è riservato
al download manuale e resta escluso dai piani agente e dai comandi di installazione.
Per caricarlo via API invia il file cifrato con `X-Infrared-Type: secret-password`.
Il catalogo riporta `"secret": true` e `"password_protected": true`.

#### Secret con chiavi VPS per gli aggiornamenti automatici

1. Crea un client per ciascuna VPS e assegna un token diverso a ognuna.
   In **Permessi** abilita la lettura del componente, ad esempio `api-prod-token`.
   Puoi inserire il nome anche prima di pubblicare la prima versione.
2. Avvia `infrared agent` sulla VPS con `INFRARED_URL` e `INFRARED_TOKEN`.
   Al primo avvio genera una coppia di chiavi age e registra sul server solo la
   chiave pubblica. Anche `infrared agent -once` effettua la registrazione con un piano vuoto.
3. Controlla **Client → Stato → Chiave pubblica age**. Verifica la chiave con
   quella riportata nei log dell’agente, soprattutto dopo una reinstallazione.
4. In **File e versioni → Carica file → Secret · Chiavi VPS**, inserisci il nome
   del componente e la versione. Spunta le VPS destinatarie e scegli il file in
   chiaro. Puoi selezionare anche una VPS offline con chiave registrata e permesso
   di lettura. Usa il pulsante di aggiornamento per rilevare gli agenti appena avviati.

![Selezione di due VPS per un Secret con chiavi age registrate dagli agenti](docs/screenshots/it/secret.png)

Il browser cifra il file per le VPS selezionate e ricontrolla le chiavi e i permessi
prima di pubblicare. Se una chiave o un permesso cambia, verifica la selezione.
La selezione vale per quella versione. I permessi regolano il download del file
cifrato, il piano agente determina dove installarlo e quando riavviare il servizio.

Apri **Aggiungi altre chiavi pubbliche** per includere destinatari esterni. Per
un file già cifrato in formato age binario lascia vuota la selezione e il campo
delle chiavi aggiuntive.

Per cifrare dalla CLI assegna la chiave pubblica a `VPS_RECIPIENT`.
Aggiungi un’opzione `-r` per ogni altro destinatario. Con il permesso di scrittura
su `api-prod-token`, esegui i comandi seguenti.

```sh
age -r "$VPS_RECIPIENT" -o token.age token.txt
infrared push -secret token.age api-prod-token@1.0.0
```

Puoi anche caricare `token.age` in **File e versioni → Carica file → Secret · Chiavi VPS**
oppure eseguire `infrared publish -data /srv/infrared -secret token.age api-prod-token@1.0.0`
sul server. Entrambe le API di caricamento accettano `X-Infrared-Type: secret`.
Il catalogo riporta `"secret": true` per queste release. Usa un nome distinto per
ogni Secret. Il tipo resta vincolato al nome anche dopo aver eliminato tutte le versioni.

**Chiave privata e sostituzione di una VPS.** L’agente riutilizza la chiave già
presente in `/etc/infrared/age.key`. Alla prima esecuzione come root genera il file
in quel percorso con permessi `0600`. Se il file manca e l’agente gira come utente
ordinario, usa la directory di configurazione dell’utente, di solito
`~/.config/infrared/age.key` su Linux. Puoi indicare un percorso persistente con
`INFRARED_AGE_KEY_FILE=/percorso/vps.key` in `/etc/infrared/client.env`. La chiave
deve essere un’identità age nativa senza passphrase con permessi `0600` o `0400`.
Conserva una copia privata per il ripristino. Ogni VPS deve avere un’identità distinta.

La prima chiave registrata resta associata al client. Per sostituirla usa
**Rigenera token**, imposta il nuovo token sulla VPS e riavvia l’agente.
Se cambi chiave, pubblica una nuova versione cifrata per i nuovi destinatari.
Le versioni precedenti richiedono le chiavi originarie.

In **Piano agente → Secret**, scegli
`api-prod-token`, imposta la destinazione in chiaro `/etc/api/token` e indica
`api.service` per riavviare il servizio dopo l’installazione. Se prima usavi
`/etc/api/token.age`, aggiorna la destinazione e configura il servizio per leggere
direttamente il token decifrato.

![Piano agente con la destinazione del Secret e il servizio systemd da riavviare](docs/screenshots/it/secret-plan.png)

L’agente controlla dimensione e SHA-256 del file cifrato, poi lo decifra sulla VPS.
Al termine della verifica di integrità, sostituisce atomicamente il file di
destinazione con permessi `0600`. Il proprietario è l’utente che esegue l’agente.
Se la decifratura fallisce, il file precedente resta al suo posto e il servizio
continua a funzionare. Se il contenuto e i permessi sono già aggiornati, l’agente
riprova solo un eventuale riavvio rimasto in sospeso.

Se `api.service` usa un altro utente, puoi usare [LoadCredential di systemd](https://www.freedesktop.org/software/systemd/man/latest/systemd.exec.html#LoadCredential=)
nell’unità di `api.service`. Il processo legge il token da `$CREDENTIALS_DIRECTORY/api-token`.

```ini
[Service]
LoadCredential=api-token:/etc/api/token
```

Per la rotazione genera un nuovo token, cifralo per i destinatari attuali,
pubblica una nuova versione e revoca il vecchio token presso il fornitore. La revoca
della lettura blocca i download futuri. Le copie già scaricate restano sui client.

### Installare una versione su più client

1. In **File e versioni**, premi **Installa** sulla riga della release desiderata.
2. Seleziona uno o più client. Puoi filtrare per nome e selezionare tutti i client
   visibili. Servono il permesso di lettura e una voce di tipo compatibile nel
   **Piano agente**. Ogni client mantiene la propria destinazione e i propri riavvii.

   ![vps-milano e vps-roma selezionati per il rollback ad api-linux 1.0.0. Il client CI è escluso perché privo del permesso di lettura.](docs/screenshots/it/install.png)

3. Premi **Rivedi selezione**, controlla i rollback e conferma con **Installa su N client**.

Il server fissa la versione e accoda le richieste in un'unica transazione.
Se una destinazione non è valida, nessun piano viene modificato. Gli agenti
connessi lavorano in parallelo e ogni installazione ha un esito indipendente.
Gli agenti offline applicano il piano alla riconnessione. Puoi seguire gli
esiti nella finestra o in **Client → Stato**. Per riprendere gli aggiornamenti
automatici scegli **Segui l’ultima versione** per il singolo client.

## API

Invia `Authorization: Bearer <token>` con ogni richiesta. Per modificare client
e piani o richiedere un aggiornamento manuale usa `If-Match` con l'ultimo `ETag`
completo di virgolette ottenuto da `GET /admin/api/clients`. Per eliminare una
release usa invece il suo SHA-256 tra virgolette in `If-Match`. Se ricevi `412`,
ricarica i dati prima di riprovare. Le richieste di configurazione hanno un limite
di 1 MiB. I file usano il limite `-max-push-bytes`.

Per confrontare il disco con l’archivio attivo invia `{"target":"disk"}` a `POST /admin/api/storage/check`. Per le operazioni sull’archivio usa in `If-Match` la revisione restituita da `GET /admin/api/storage`. La verifica accetta ad esempio `{"target":"s3","s3":{"bucket":"esempio-infrared","region":"eu-west-1"}}`. Interroga lo stesso GET fino a `running: false`.

Per impostare le chiavi via API aggiungi al corpo di `POST /admin/api/storage/check`
il campo `credentials` accanto a `s3`. Con `mode: keys` invia `access_key_id`,
`secret_access_key` ed eventualmente `session_token`. Per riutilizzare le chiavi
manda `{"mode":"saved"}`, per il ruolo o il profilo del server `{"mode":"server"}`.
Lo stato riporta `saved_keys` per la destinazione proposta e `active_keys` per
l'archivio in uso.

| Metodo e percorso | Token | Funzione |
|---|---|---|
| `GET /admin/api/storage` | Amministratore | Stato della verifica, avanzamento della migrazione e revisione |
| `POST /admin/api/storage/check` | Amministratore | Salva la destinazione e verifica il catalogo in background |
| `POST /admin/api/storage/migrate` | Amministratore | Copia e verifica le versioni mancanti dall’archivio attivo |
| `POST /admin/api/storage/activate` | Amministratore | Ripete la verifica e attiva la destinazione |
| `POST /admin/api/storage/adopt` | Amministratore | Salva in SQLite i flag S3 del server in esecuzione |
| `GET /admin/api/clients` | Amministratore | Client, permessi, piani, catalogo e revisione |
| `GET /admin/api/status` | Amministratore | Stato, chiave pubblica `age_public_key` se registrata, versioni, errori e aggiornamenti manuali |
| `POST /admin/api/clients/{name}/updates/{component}` | Amministratore | Aggiorna un componente del piano con versione facoltativa, risposta `202` e `ETag` aggiornato |
| `POST /v1/updates/next` | Client | Attende una richiesta per il proprio piano (`X-Infrared-Plan`) per un massimo di 25 secondi |
| `POST /v1/status` | Client | Registra l'esito di un controllo o aggiornamento per il proprio token |
| `POST /admin/api/clients` | Amministratore | Azione JSON su un client |
| `POST /admin/api/import` | Amministratore | Importa il vecchio YAML dei permessi nel database vuoto |
| `POST /admin/api/clients/{name}/import` | Amministratore | Importa il piano YAML di una VPS |
| `GET /admin/api/releases` | Amministratore | Tutte le release e i piani associati |
| `GET /admin/api/releases/{name}/{version}` | Amministratore | Scarica una versione |
| `POST /admin/api/releases/{name}/{version}/install` | Amministratore | Fissa la release e richiede l'installazione sui client selezionati |
| `PUT /admin/api/releases/{name}/{version}` | Amministratore | Carica un file o un Secret cifrato |
| `DELETE /admin/api/releases/{name}/{version}` | Amministratore | Elimina una versione |
| `POST /v1/age-key` | Client | Registra `{"age_public_key":"age1…"}` per il client autenticato. Risponde `204` per la stessa chiave e `409` per una chiave diversa |
| `GET /v1/config` | Client | Solo il piano associato al token |
| `GET /v1/releases` | Client | Catalogo filtrato |
| `GET /v1/files/{name}/{version}` | Client | Download |
| `PUT /v1/files/{name}/{version}` | Client | Push |

Per installare una release su più client invia a `/install` il corpo
`{"clients":["vps-01","vps-02"],"sha256":"<sha256>"}` con il digest del catalogo
e l'`If-Match` dei client. La risposta `202` include l'`ETag` aggiornato e una
richiesta per nome client. Cerca ogni ID in `GET /admin/api/status` per l'esito.

Per un aggiornamento manuale del singolo client invia `{"version":"1.0.0"}` per fissare una release,
`{"version":""}` per seguire l'ultima o un corpo vuoto per mantenere il piano.
Usa l'`ETag` della risposta per la modifica successiva. Una versione incompatibile
o una richiesta in corso per una versione diversa restituisce `409`.

Esempio di richiesta JSON per creare un client con un piano completo.

```json
{
  "action": "create",
  "name": "vps-api",
  "read": ["api-linux-amd64", "web-docker-amd64"],
  "write": [],
  "config": {
    "interval": "5m",
    "self_update": false,
    "builds": [
      {"name": "api-linux-amd64", "out": "/opt/api/api", "exec": true,
       "interval": "1m", "systemd": "api.service"}
    ],
    "images": [
      {"name": "web-docker-amd64", "version": "1.2.0",
       "compose": {"file": "/opt/stack/compose.yaml", "service": "web"}}
    ]
  }
}
```

Per modificare i permessi usa `action: update` con `name`, `read` e `write`.
Se ometti `config` il piano resta invariato. Per sostituire solo il piano usa
`action: plan`, `name` e `config`. Con `config: {}` lo svuoti. Le azioni `rotate` e
`delete` richiedono il nome. Solo `create` e `rotate` restituiscono `token`.
Un token sconosciuto riceve `401`, un push vietato `403` e un download non autorizzato `404`.

## Migrazione da YAML

I flag `serve -clients`, `-readers`, `-publishers` e `agent -config` e il token
condiviso del server sono stati rimossi. I file YAML sono usati solo per l'importazione.

1. Avvia il server con `-web`. Se non ci sono client, scegli **Importa clients.yaml**
   con il [formato unificato](examples/clients.example.yaml). Gli hash restano validi.
   Se usavi i due vecchi file, converti `components` in `read` o `write` e conserva
   nomi e token univoci. Se usavi un token condiviso, crea un client per VPS.
2. Per ogni VPS seleziona **Piano agente → Importa client.yaml** e carica il
   [vecchio piano](examples/client.example.yaml) con percorsi assoluti. L'importazione sostituisce
   il piano dopo la conferma. Il campo `server` viene ignorato. Le due API di importazione
   accettano lo YAML direttamente nel corpo della richiesta.
3. Aggiorna il binario e l'unità systemd delle VPS, imposta URL e token e riavvia
   l'agente senza `-config`. Ferma eventuali comandi periodici sulle stesse destinazioni.

## Push da client autorizzati

Sul client `ci-api` carica `INFRARED_TOKEN` nell'ambiente e usa uno dei due comandi.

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

## Pubblicare e installare file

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

Le opzioni di attivazione si applicano a ciascuna voce del piano o al singolo comando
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
Per Compose l'agente memorizza il tag e l'ID dell'ultima immagine attivata.
Se cambiano, ricrea il servizio anche quando l'immagine è già in cache.
In assenza di questa registrazione il primo aggiornamento manuale ricrea il servizio.
Negli altri casi, a parità di file o immagine, il client riprova solo dopo un tentativo
fallito. Se l'attivazione fallisce, il client conserva l'aggiornamento e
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

Abilita **Aggiorna Infrared** nel piano e concedi la lettura del binario per la VPS. Dopo la sostituzione
del binario l'agente attende i lavori in corso e si riavvia con gli stessi argomenti.
Con `-once` termina dopo l'installazione. Per aggiornare manualmente il client puoi
eseguire `infrared self-update`. L'utente deve poter
scrivere nella directory del binario. Il comando controlla il percorso del programma
nei metadati Go, sistema e architettura, sostituisce il file e, in modalità periodica,
riesegue il processo di aggiornamento. Gli altri processi Infrared useranno la nuova
versione al loro prossimo avvio. Il confronto con la release più alta si basa sul
contenuto del binario locale. Pubblica prima la versione in uso per evitare di
tornare a una build più vecchia presente sul server.

## Struttura del progetto

Compila dalla radice del modulo. Il punto di ingresso in `main.go` richiama
`internal/app`, che gestisce i comandi CLI, le API HTTP, i permessi e SQLite.

- `internal/agent/` esegue il client, installa le release e riavvia i servizi.
- `internal/storage/` gestisce le release su disco e su S3 e le migrazioni.
- `internal/protocol/` definisce i dati e le regole di validazione comuni a server e agenti.
- `internal/secrets/` gestisce le identità age e le intestazioni dei file cifrati.
- `web/` contiene la console e le risorse incorporate nel binario.
- `examples/` contiene esempi YAML per importare client e piani di installazione.

### Ricompilare la libreria age del browser

Il binario Go include `web/age-worker.js`. Per aggiornare il worker dopo una modifica
a `scripts/age/worker.js` usa Node.js e npm dalla radice del progetto.

```sh
npm ci --prefix scripts/age
npm --prefix scripts/age run build
go build .
```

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
ExecStart=/usr/local/bin/infrared agent
Restart=on-failure
RestartSec=15s

[Install]
WantedBy=multi-user.target
```

In `/etc/infrared/client.env` imposta `INFRARED_TOKEN` e `INFRARED_URL`, una variabile per riga. Assegna al file i permessi 0600. Avvia il servizio e controlla i log.

```sh
systemctl daemon-reload
systemctl enable --now infrared-agent.service
journalctl -u infrared-agent.service -f
```

Dopo aver modificato le variabili d'ambiente, esegui `systemctl restart infrared-agent.service`.

## Verifica

```sh
go test -race ./...
go vet ./...
```

I test usano server temporanei su localhost e directory isolate. Coprono autenticazione,
versionamento, scritture interrotte, installazioni ripetute, rollback, download corrotti,
controllo periodico, migrazione YAML, persistenza SQLite, aggiornamenti simultanei, errori parziali,
riavvii selettivi e rifiuto di un autoaggiornamento non valido.

Il test tra bucket crea e rimuove un secondo bucket temporaneo. Il test di integrazione richiede un servizio S3 locale isolato con un bucket
`infrared-test` già creato e con chiave di accesso e chiave segreta entrambe impostate a `test`.

```sh
INFRARED_TEST_S3_ENDPOINT=http://127.0.0.1:9000 go test -race -run TestS3 -count=1 ./...
```
