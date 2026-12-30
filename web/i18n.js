"use strict";

// Each message has an Italian and an English version. Only placeholders receive data.
const messages = {
  // Console
  language: {it: "Lingua", en: "Language"},
  clients: {it: "Client", en: "Clients"},
  files: {it: "File e versioni", en: "Files and versions"},
  logout: {it: "Esci", en: "Sign out"},
  signInTitle: {it: "Accesso amministratore", en: "Administrator sign-in"},
  signInIntro: {it: "Gestisci client, release e piani di aggiornamento.", en: "Manage clients, releases and deployment plans."},
  adminToken: {it: "Token amministratore", en: "Admin token"},
  enterToken: {it: "Inserisci il token", en: "Enter your token"},
  signIn: {it: "Accedi", en: "Sign in"},
  reloadClients: {it: "Ricarica client e catalogo", en: "Reload clients and catalog"},
  newClient: {it: "Nuovo client", en: "New client"},
  searchClients: {it: "Cerca client", en: "Search clients"},
  searchPlaceholder: {it: "Cerca client…", en: "Search clients…"},
  noClientsTitle: {it: "Nessun client configurato", en: "No clients configured"},
  noClientsHint: {it: "Crea il primo client per assegnargli i permessi.", en: "Create your first client to assign permissions."},
  importClients: {it: "Importa clients.yaml", en: "Import clients.yaml"},
  rotate: {it: "Rigenera token", en: "Rotate token"},
  revoke: {it: "Revoca", en: "Revoke"},
  clientName: {it: "Nome client", en: "Client name"},
  exampleClient: {it: "es. vps-milano", en: "e.g. vps-milano"},
  status: {it: "Stato", en: "Status"},
  permissions: {it: "Permessi", en: "Permissions"},
  plan: {it: "Piano agente", en: "Agent plan"},
  refreshStatus: {it: "Aggiorna stato", en: "Refresh status"},
  installedVersions: {it: "Versioni installate", en: "Installed versions"},
  use: {it: "Usa", en: "Use"},
  updateNow: {it: "Aggiorna ora", en: "Update now"},
  updateHint: {it: "per scegliere una versione o fare un rollback. Per le immagini, la versione conferma il caricamento, non il riavvio del container.", en: "to choose a version or roll back. For images, the version confirms the image was loaded. Check activation to verify the container restart."},
  recentErrors: {it: "Errori recenti", en: "Recent errors"},
  componentPermissions: {it: "Permessi per componente", en: "Component permissions"},
  permissionHint: {it: "La lettura consente il download, la scrittura autorizza il push di nuove versioni.", en: "Read access allows downloads. Write access allows publishing new versions."},
  component: {it: "Componente", en: "Component"},
  read: {it: "Lettura", en: "Read"},
  write: {it: "Scrittura", en: "Write"},
  unpublishedName: {it: "Nome componente non pubblicato", en: "Unpublished component name"},
  add: {it: "Aggiungi", en: "Add"},
  vpsUpdates: {it: "Aggiornamenti sulla VPS", en: "VPS updates"},
  planHint: {it: "Scegli File per build e configurazioni o Secret per token e chiavi API cifrati. Abilita la lettura in Permessi, poi segui le nuove versioni o fissane una.", en: "Choose File for builds and configuration files or Secret for encrypted tokens and API keys. Grant read access in Permissions, then follow new releases or pin a version."},
  defaultInterval: {it: "Intervallo predefinito", en: "Default interval"},
  selfUpdate: {it: "Aggiorna Infrared", en: "Update Infrared"},
  selfHint: {it: "Abilita la lettura del binario per la VPS, ad esempio infrared-linux-amd64.", en: "Grant read access to the binary for this VPS, such as infrared-linux-amd64."},
  dockerImage: {it: "Immagine Docker", en: "Docker image"},
  importPlan: {it: "Importa client.yaml", en: "Import client.yaml"},
  emptyPlan: {it: "Un piano vuoto sospende gli aggiornamenti e lascia intatti i file e i container già installati.", en: "An empty plan pauses updates and keeps existing files and containers in place."},
  cancel: {it: "Annulla", en: "Cancel"},
  save: {it: "Salva modifiche", en: "Save changes"},
  reloadCatalog: {it: "Ricarica catalogo", en: "Reload catalog"},
  file: {it: "File", en: "File"},
  fileExamples: {it: "Build e file di configurazione", en: "Builds and configuration files"},
  secret: {it: "Secret", en: "Secret"},
  agePublicKey: {it: "Chiave pubblica age", en: "Public age key"},
  recipientVPS: {it: "VPS destinatarie", en: "Recipient VPSs"},
  recipientCount: {it: "{0} selezionate", en: "{0} selected"},
  refreshKeys: {it: "Aggiorna elenco e chiavi delle VPS", en: "Refresh VPS list and keys"},
  keyPending: {it: "In attesa della chiave age", en: "Waiting for an age key"},
  missingAgentKeys: {it: "Nessuna VPS registrata. Avvia infrared agent su ogni VPS.", en: "No VPSs registered. Start infrared agent on each VPS."},
  keyHelp: {it: "Per abilitare una VPS assegna la lettura in Permessi. Configura la destinazione nel Piano agente per l’installazione automatica.", en: "Grant read access in Permissions to enable a VPS. Set its destination in Agent plan for automatic installation."},
  extraKeys: {it: "Aggiungi altre chiavi pubbliche", en: "Add other public keys"},
  recipientChanged: {it: "Chiave o permessi modificati. Aggiorna l’elenco e verifica i destinatari.", en: "A key or permission changed. Refresh the list and check the recipients."},
  incompatibleType: {it: "Questo nome è già in uso per un altro tipo. Scegli un nome diverso.", en: "This name is in use for another type. Choose a different name."},
  secretPassword: {it: "Secret · Password", en: "Secret · Password"},
  secretVPS: {it: "Secret · Chiavi VPS", en: "Secret · VPS keys"},
  secretPasswordLabel: {it: "Password del Secret", en: "Secret password"},
  repeatPassword: {it: "Conferma password", en: "Confirm password"},
  passwordHint: {it: "Il browser cifra il file con age prima dell’invio. Usa una password lunga e unica. Per scaricare il file servirà la stessa password. Distribuzione solo manuale.", en: "Your browser encrypts the file with age before upload. Use a long, unique password. You’ll need it to download this file. Manual downloads only."},
  publicKeys: {it: "Chiavi pubbliche age delle VPS, separate da spazi", en: "VPS public age keys, separated by spaces"},
  missingPassword: {it: "Inserisci la password del Secret.", en: "Enter the Secret password."},
  passwordMismatch: {it: "Le password non coincidono.", en: "The passwords do not match."},
  passwordFailed: {it: "Password errata o file cifrato danneggiato.", en: "Incorrect password or damaged encrypted file."},
  cryptoUnavailable: {it: "Per la cifratura locale apri la console via HTTPS o su localhost con un browser aggiornato.", en: "Open the console over HTTPS or localhost in a current browser for local encryption."},
  encryptFailed: {it: "Cifratura non riuscita. Verifica le chiavi pubbliche e la memoria disponibile.", en: "Encryption failed. Check the public keys and available memory."},
  decryptDownload: {it: "Decifra e scarica", en: "Decrypt and download"},
  localDecrypt: {it: "La decifratura avviene nel browser. Il file scaricato sarà in chiaro.", en: "Decryption runs in your browser. The downloaded file will contain plaintext."},
  enterRecipientName: {it: "Indica il componente", en: "Enter the component name"},
  secretHint: {it: "Seleziona le VPS per cifrare il file nel browser. Se il file è già cifrato con age, lascia vuoti i destinatari.", en: "Select the target VPSs to encrypt locally. Leave recipients empty for an existing age file."},
  invalidSecret: {it: "Seleziona almeno una VPS, aggiungi una chiave pubblica o scegli un file age già cifrato in formato binario.", en: "Select a VPS, add a public key or choose a file already encrypted in binary age format."},
  secretMode: {it: "L’agente usa la chiave age locale per installare il Secret in chiaro con permessi 0600. Il riavvio avviene dopo l’installazione. Il primo avvio genera la chiave e registra la parte pubblica.", en: "The agent uses its local age key to install the plaintext Secret with mode 0600 before restarting the service. On first start, the agent generates a key and registers the public key."},
  uploadBuild: {it: "Carica file", en: "Upload file"},
  fileHint: {it: "Usa File per build e configurazioni. Per i Secret scegli Password per i download manuali o Chiavi VPS per gli aggiornamenti automatici.", en: "Use File for builds and configuration files. For Secrets, choose Password for manual downloads or VPS keys for automatic updates."},
  fileMode: {it: "Per i file di configurazione lascia disattivata l’opzione Eseguibile. I permessi sono 0644 per i file normali e 0600 per i Secret decifrati.", en: "Leave Executable unchecked for configuration files. Infrared installs regular files with mode 0644 and decrypted Secrets with mode 0600."},
  searchFiles: {it: "Cerca file e versioni", en: "Search files and versions"},
  findFile: {it: "Cerca nome, versione, tag o SHA-256…", en: "Search by name, version, tag or SHA-256…"},
  fileType: {it: "Tipo di file", en: "File type"},
  all: {it: "Tutti", en: "All"},
  selectVisible: {it: "Seleziona tutti i client visibili", en: "Select all visible clients"},
  review: {it: "Rivedi selezione", en: "Review selection"},
  uploadHint: {it: "Una versione già pubblicata non può essere sovrascritta. Per le immagini Docker usa", en: "Published versions cannot be overwritten. For Docker images, use"},
  componentName: {it: "Nome componente", en: "Component name"},
  exampleBuild: {it: "es. api-config-prod", en: "e.g. api-config-prod"},
  version: {it: "Versione", en: "Version"},
  chooseFile: {it: "Scegli file", en: "Choose file"},
  noFile: {it: "Nessun file selezionato", en: "No file selected"},
  publish: {it: "Pubblica", en: "Publish"},
  close: {it: "Chiudi", en: "Close"},
  copyDigest: {it: "Copia SHA-256", en: "Copy SHA-256"},
  deleteVersion: {it: "Elimina versione", en: "Delete version"},
  versionToInstall: {it: "Versione da installare", en: "Version to install"},
  latestAvailable: {it: "Ultima disponibile", en: "Latest available"},
  interval: {it: "Intervallo", en: "Interval"},
  default: {it: "Predefinito", en: "Default"},
  executable: {it: "Eseguibile", en: "Executable"},
  destination: {it: "Destinazione", en: "Destination"},
  restartSystemd: {it: "Riavvia systemd", en: "Restart systemd service"},
  optionalUnit: {it: "Facoltativo · api.service", en: "Optional · api.service"},
  composeFile: {it: "File Compose", en: "Compose file"},
  optionalFile: {it: "Facoltativo · /opt/compose.yaml", en: "Optional · /opt/compose.yaml"},
  composeService: {it: "Servizio da ricreare", en: "Service to recreate"},
  optionalService: {it: "Facoltativo · frontend", en: "Optional · frontend"},
  removeTarget: {it: "Rimuovi dal piano", en: "Remove from plan"},
  tokenHint: {it: "Conserva il token adesso. Non potrai più visualizzarlo. Impostalo sul client come", en: "Save this token now. You will only see it once. On the client, set it as"},
  clientToken: {it: "Token client", en: "Client token"},
  copyToken: {it: "Copia token", en: "Copy token"},
  // Clients
  accessCounts: {it: "Lettura {0} · Scrittura {1}", en: "Read {0} · Write {1}"},
  noResults: {it: "Nessun risultato", en: "No results"},
  noClients: {it: "Nessun client", en: "No clients"},
  unpublished: {it: "Non pubblicato", en: "Unpublished"},
  createClient: {it: "Crea client", en: "Create client"},
  firstComponent: {it: "Aggiungi il primo componente per nome.", en: "Enter the name of the first component."},
  unsaved: {it: "Modifiche non salvate", en: "Unsaved changes"},
  discard: {it: "Vuoi scartare le modifiche non salvate?", en: "Discard unsaved changes?"},
  discardChanges: {it: "Scarta modifiche", en: "Discard changes"},
  import: {it: "Importa", en: "Import"},
  saved: {it: "Modifiche salvate", en: "Changes saved"},
  tokenFor: {it: "Token di {0}", en: "Token for {0}"},
  connectionLost: {it: "Connessione interrotta. Ricarica per verificare lo stato.", en: "Connection lost. Reload to check the status."},
  invalidComponent: {it: "Nome componente non valido. Usa lettere, numeri, punti, trattini e underscore, iniziando con una lettera o un numero.", en: "Invalid component name. Start with a letter or number and use only letters, numbers, dots, hyphens and underscores."},
  selectAccess: {it: "Seleziona lettura o scrittura nella riga evidenziata.", en: "Select read or write access in the highlighted row."},
  invalidClient: {it: "Inserisci un nome client valido. Usa lettere, numeri, punti, trattini e underscore, iniziando con una lettera o un numero.", en: "Enter a valid client name. Start with a letter or number and use only letters, numbers, dots, hyphens and underscores."},
  needPermission: {it: "Seleziona almeno un permesso. Per rimuovere tutti gli accessi usa Revoca.", en: "Select at least one permission. To remove all access, use Revoke."},
  rotateConfirm: {it: "Rigenerare il token di {0}? Il token attuale verrà revocato e la chiave age verrà registrata al prossimo avvio dell’agente.", en: "Rotate the token for {0}? The current token will be revoked. The agent will register its age key on the next startup."},
  revokeConfirm: {it: "Rimuovere {0} e revocare subito tutti i suoi permessi?", en: "Remove {0} and immediately revoke all its permissions?"},
  copied: {it: "Copiato", en: "Copied"},
  copyManually: {it: "Copia manualmente", en: "Copy manually"},
  latest: {it: "Ultima", en: "Latest"},
  selectComponent: {it: "Scegli componente", en: "Choose a component"},
  replacePlan: {it: "Sostituire il piano di {0} con {1}?", en: "Replace the plan for {0} with {1}?"},
  importAccess: {it: "Importare i permessi da {0} in SQLite?", en: "Import permissions from {0} into SQLite?"},
  // Activity
  verified: {it: "Verificata", en: "Verified"},
  catalog: {it: "Catalogo", en: "Catalog"},
  resolve: {it: "Ricerca versione", en: "Version lookup"},
  installStage: {it: "Installazione", en: "Installation"},
  activate: {it: "Attivazione", en: "Activation"},
  restart: {it: "Riavvio agente", en: "Agent restart"},
  now: {it: "adesso", en: "just now"},
  secondsAgo: {it: "{0} s fa", en: "{0}s ago"},
  minutesAgo: {it: "{0} min fa", en: "{0} min ago"},
  hoursAgo: {it: "{0} h fa", en: "{0}h ago"},
  daysAgo: {it: "{0} g fa", en: "{0}d ago"},
  unavailable: {it: "Stato non disponibile", en: "Status unavailable"},
  never: {it: "Mai connesso", en: "Never connected"},
  lastSeen: {it: "Ultimo contatto {0}", en: "Last seen {0}"},
  error: {it: "Errore", en: "Error"},
  waitingForClient: {it: "In attesa della prima richiesta autenticata.", en: "Waiting for the first authenticated request."},
  noVersions: {it: "Nessuna versione segnalata.", en: "No versions reported."},
  installed: {it: "Installata", en: "Installed"},
  lastCheck: {it: "Ultimo controllo", en: "Last check"},
  update: {it: "Aggiornamento", en: "Update"},
  pinned: {it: "Fissa {0}", en: "Pinned to {0}"},
  latestVersion: {it: "Ultima versione", en: "Latest version"},
  outsidePlan: {it: "Fuori piano", en: "Outside plan"},
  waiting: {it: "In attesa", en: "Pending"},
  noErrors: {it: "Nessun errore registrato.", en: "No errors recorded."},
  queued: {it: "In coda", en: "Queued"},
  running: {it: "In corso", en: "In progress"},
  current: {it: "Già presente", en: "Already installed"},
  updated: {it: "Aggiornata", en: "Updated"},
  noReport: {it: "Esito non ricevuto", en: "No result received"},
  expired: {it: "Richiesta scaduta", en: "Request expired"},
  replaced: {it: "Richiesta sostituita", en: "Request replaced"},
  saveFirst: {it: "Salva o annulla le modifiche al piano prima di continuare.", en: "Save or discard plan changes before continuing."},
  updateName: {it: "Aggiorna {0}", en: "Update {0}"},
  manualRequest: {it: "Richiesta manuale", en: "Manual request"},
  updateQuestion: {it: "Aggiornare {0} su {1}?", en: "Update {0} on {1}?"},
  unconfirmedVersion: {it: "Versione non confermata", en: "Version unconfirmed"},
  planPinned: {it: "Piano fisso alla {0}", en: "Plan pinned to {0}"},
  planLatest: {it: "Il piano segue l’ultima versione", en: "Plan follows the latest version"},
  restartHint: {it: "È configurato il riavvio di {0}.", en: "The agent is configured to restart {0}."},
  recreateHint: {it: "È configurata la ricreazione del servizio Compose {0}.", en: "The agent is configured to recreate the Compose service {0}."},
  loadingVersions: {it: "Caricamento versioni…", en: "Loading versions…"},
  noAvailableVersions: {it: "Nessuna versione disponibile", en: "No versions available"},
  publishFirst: {it: "Pubblica una versione compatibile prima di procedere.", en: "Publish a compatible version before continuing."},
  followLatest: {it: "Segui l’ultima versione", en: "Follow the latest version"},
  notAvailable: {it: "Non disponibile", en: "Unavailable"},
  selectAvailable: {it: "Scegli una versione disponibile.", en: "Choose an available version."},
  rollbackFrom: {it: "Rollback da {0} a {1}.", en: "Roll back from {0} to {1}."},
  pinHint: {it: "Il piano resterà fisso alla {0} fino a una nuova scelta.", en: "The plan will stay pinned to {0} until you change it."},
  latestHint: {it: "L’agente installerà l’ultima versione disponibile e seguirà le nuove release.", en: "The agent will install the latest version and follow new releases."},
  queueHint: {it: "Se l’agente è offline, la richiesta resterà in coda per 10 minuti.", en: "If the agent is offline, the request will stay queued for 10 minutes."},
  savedPlanHint: {it: "Il piano verrà salvato subito. Anche se la richiesta scade dopo 10 minuti, l’agente applicherà il piano alla riconnessione.", en: "The plan will be saved immediately. Even if the request expires after 10 minutes, the agent will apply the plan when it reconnects."},
  confirmRollback: {it: "Conferma rollback", en: "Confirm rollback"},
  saveUpdate: {it: "Salva e aggiorna", en: "Save and update"},
  listUnavailable: {it: "Elenco non disponibile", en: "List unavailable"},
  planUpdated: {it: "Piano aggiornato", en: "Plan updated"},
  signInAgain: {it: "Accedi di nuovo per continuare.", en: "Sign in again to continue."},
  statusFailed: {it: "Impossibile aggiornare lo stato. Riprovo tra 15 secondi.", en: "Unable to refresh status. Retrying in 15 seconds."},
  // Releases
  operationFailed: {it: "Operazione non riuscita.", en: "Operation failed."},
  oneComponent: {it: "{0} componente", en: "{0} component"},
  manyComponents: {it: "{0} componenti", en: "{0} components"},
  oneVersion: {it: "{0} versione", en: "{0} version"},
  manyVersions: {it: "{0} versioni", en: "{0} versions"},
  onePrevious: {it: "1 versione precedente", en: "1 previous version"},
  manyPrevious: {it: "{0} versioni precedenti", en: "{0} previous versions"},
  hidePrevious: {it: "Nascondi precedenti", en: "Hide previous versions"},
  changeFilters: {it: "Nessun risultato. Prova a cambiare i filtri.", en: "No results. Try changing the filters."},
  noReleases: {it: "Nessuna release pubblicata. Carica un file o pubblica un’immagine con Infrared.", en: "No releases yet. Upload a file or publish an image with Infrared."},
  newVersion: {it: "Nuova versione", en: "New version"},
  install: {it: "Installa", en: "Install"},
  details: {it: "Dettagli", en: "Details"},
  download: {it: "Scarica", en: "Download"},
  delete: {it: "Elimina", en: "Delete"},
  loading: {it: "Caricamento…", en: "Loading…"},
  deleteQuestion: {it: "Eliminare {0}?", en: "Delete {0}?"},
  content: {it: "Contenuto", en: "Contents"},
  imageID: {it: "ID immagine", en: "Image ID"},
  fixedPlans: {it: "Piani con versione fissa", en: "Plans pinned to this version"},
  noPlans: {it: "Nessuno", en: "None"},
  followingPlans: {it: "Piani che seguono l’ultima versione", en: "Plans following the latest version"},
  permanent: {it: "Il file verrà rimosso dal catalogo e dall’archivio delle release.", en: "The file will be removed from the catalog and release storage."},
  cannotDownload: {it: "I piani con versione fissa non potranno più scaricarla.", en: "Clients pinned to this version will no longer be able to download it."},
  newLatest: {it: "La versione {0} diventerà l’ultima disponibile. Gli agenti che la seguono potrebbero tornare a quella versione.", en: "Version {0} will become the latest available release. Agents following the latest release may roll back to it."},
  lastRelease: {it: "Non rimarranno versioni disponibili per questo componente.", en: "No versions will remain for this component."},
  plansUnchanged: {it: "I piani resteranno invariati.", en: "Plans will remain unchanged."},
  planInfo: {it: "I piani indicano la configurazione richiesta. Le versioni installate sulle VPS potrebbero differire.", en: "Plans show the requested configuration. Installed versions on each VPS may differ."},
  deleted: {it: "Eliminata {0}.", en: "Deleted {0}."},
  downloading: {it: "Download di {0}…", en: "Downloading {0}…"},
  downloaded: {it: "Download di {0} completato.", en: "Downloaded {0}."},
  invalidUpload: {it: "Indica un nome valido, una versione X.Y.Z e un file non vuoto.", en: "Enter a valid name, an X.Y.Z version and a non-empty file."},
  published: {it: "Pubblicata {0}.", en: "Published {0}."},
  // Group installation
  noRead: {it: "Lettura non autorizzata", en: "No read access"},
  noTarget: {it: "Componente assente dal piano o tipo diverso", en: "Component missing from plan or type mismatch"},
  alreadyUpdating: {it: "Aggiornamento già in corso", en: "Update already in progress"},
  following: {it: "Segue l’ultima", en: "Follows latest"},
  restarts: {it: "Riavvio {0}", en: "Restart {0}"},
  recreates: {it: "Ricreazione Compose {0}", en: "Recreate Compose service {0}"},
  unconfirmed: {it: "Non confermata", en: "Unconfirmed"},
  installRef: {it: "Installa {0}", en: "Install {0}"},
  loadingClients: {it: "Caricamento dei client…", en: "Loading clients…"},
  selection: {it: "{0} selezionati su {1} disponibili", en: "{0} selected out of {1} available"},
  enableTarget: {it: "Per abilitare un client, concedi la lettura e configura il componente in Piano agente.", en: "To enable a client, grant read access and configure the component in Agent plan."},
  noTargets: {it: "Nessun client disponibile per questa versione.", en: "No clients available for this version."},
  confirmInstall: {it: "Conferma installazione", en: "Confirm installation"},
  oneClient: {it: "{0} client", en: "{0} client"},
  manyClients: {it: "{0} client", en: "{0} clients"},
  oneRollback: {it: "{0} rollback", en: "{0} rollback"},
  manyRollbacks: {it: "{0} rollback", en: "{0} rollbacks"},
  offlineCount: {it: "{0} senza connessione", en: "{0} offline"},
  batchHint: {it: "La versione {0} resterà fissa nei piani selezionati. Gli agenti connessi la verificheranno subito, gli altri alla riconnessione. Si applicano i riavvii configurati.", en: "The selected plans will stay pinned to {0}. Connected agents will check it now. Others will check when they reconnect. Configured restart rules apply."},
  back: {it: "Indietro", en: "Back"},
  installOn: {it: "Installa su {0}", en: "Install on {0}"},
  sending: {it: "Invio…", en: "Sending…"},
  batchLost: {it: "Connessione interrotta. Verifica lo stato dei client prima di riprovare.", en: "Connection lost. Check client status before retrying."},
  installingOn: {it: "Installazione su {0}", en: "Installation on {0}"},
  fixedVersion: {it: "Versione fissa {0}", en: "Pinned version {0}"},
  progressHint: {it: "Puoi chiudere questa finestra e seguire gli esiti in Client → Stato. La versione resta fissa anche se la richiesta immediata scade.", en: "You can close this window and track results in Clients → Status. The version stays pinned even if the immediate request expires."},
  sentToOne: {it: "Richiesta di installazione di {0} inviata a un client.", en: "Installation request for {0} sent to one client."},
  sentTo: {it: "Richiesta di installazione di {0} inviata a {1} client.", en: "Installation request for {0} sent to {1} clients."},
  results: {it: "{0} riuscite · {1} in attesa o in corso · {2} da verificare", en: "{0} successful · {1} queued or running · {2} to review"},
  resultsFailed: {it: "Impossibile aggiornare gli esiti. Controlla Client → Stato.", en: "Unable to refresh results. Check Clients → Status."},
  checking: {it: "Richieste inviate. Verifica degli esiti…", en: "Requests sent. Checking results…"},
};

const languagePicker = document.getElementById("language");
const storageKey = "infrared.language";
let language = navigator.language?.startsWith("en") ? "en" : "it";
try {
  const saved = localStorage.getItem(storageKey);
  if (saved === "it" || saved === "en") language = saved;
} catch {
  // Storage may be disabled. Switching still works for the current page.
}

function locale() {
  return language === "it" ? "it-IT" : "en-US";
}

function tr(key, ...values) {
  return messages[key][language].replace(/\{(\d+)\}/g, (_, i) => values[i]);
}

function clientCount(n) {
  return tr(n === 1 ? "oneClient" : "manyClients", n);
}

function translateUI(root) {
  for (const el of root.querySelectorAll("[data-i18n]")) {
    el.textContent = tr(el.dataset.i18n);
  }
  for (const [key, attr] of [["aria", "aria-label"], ["title", "title"], ["placeholder", "placeholder"]]) {
    for (const el of root.querySelectorAll("[data-" + key + "]")) {
      el.setAttribute(attr, tr(el.dataset[key]));
    }
  }
}

// Keep the source of transient feedback so a language change can redraw it.
const notices = new Map();
function notifyUI(id, key, ...args) {
  const node = document.getElementById(id);
  const text = !key ? "" : key === "diagnostic" ? diagnostic(args[0]) : tr(key, ...args);
  node.textContent = text;
  if (text) notices.set(id, {key, args});
  else notices.delete(id);
}

function applyLanguage() {
  languagePicker.value = language;
  document.documentElement.lang = language;
  translateUI(document);
  for (const [id, {key, args}] of notices) {
    if (document.getElementById(id).textContent) notifyUI(id, key, ...args);
  }
}

applyLanguage();
languagePicker.onchange = () => {
  language = languagePicker.value;
  try {
    localStorage.setItem(storageKey, language);
  } catch {
    // The preference remains in memory.
  }
  applyLanguage();
  refreshLanguage();
};

// The API and older agents report errors in Italian. Translate known Infrared
// messages at display time, leaving external tool output and identifiers intact.
const apiErrors = {
  "Secret con password riservato al download manuale": "Password-protected Secrets are for manual download only.",
  "Secret non valido. Cifra il file con age in formato binario prima del caricamento.": "Invalid Secret. Encrypt the file in binary age format before uploading.",
  "Tipo incompatibile. Usa un nome distinto per i Secret e mantieni il tipo per tutte le versioni.": "Incompatible type. Use a distinct name for Secrets and keep the same type across versions.",
  "Tipo di file non valido.": "Invalid file type.",
  "un Secret richiede una destinazione non eseguibile": "a Secret requires a non-executable destination",
  "chiave age locale mancante o non valida. Controlla INFRARED_AGE_KEY_FILE e i permessi 0600": "Missing or invalid local age key. Check INFRARED_AGE_KEY_FILE and file mode 0600.",
  "decifratura del Secret fallita. Verifica destinatari e integrità del file age": "Secret decryption failed. Check the recipients and the integrity of the age file.",
  "Token amministratore non valido.": "Invalid admin token.",
  "Database non disponibile.": "Database unavailable.",
  "Catalogo non disponibile.": "Catalog unavailable.",
  "Piani non disponibili.": "Plans unavailable.",
  "Stato non disponibile.": "Status unavailable.",
  "Richiesta non disponibile.": "Request unavailable.",
  "Richiesta non valida.": "Invalid request.",
  "Richiesta JSON non valida.": "Invalid JSON request.",
  "Operazione non valida.": "Invalid operation.",
  "I dati sono cambiati. Ricarica i client prima di salvare.": "Data has changed. Reload clients before saving.",
  "Client inesistente.": "Client not found.",
  "Esiste già un client con questo nome.": "A client with this name already exists.",
  "Piano mancante.": "Missing plan.",
  "Il piano da importare è vuoto.": "The plan to import is empty.",
  "Usa /admin/api/import per importare i client.": "Use /admin/api/import to import clients.",
  "Importa un elenco non vuoto in un database senza client.": "Import a non-empty list into a database with no clients.",
  "YAML non valido. Usa clients.yaml per i permessi o client.yaml per il piano di una VPS.": "Invalid YAML. Use clients.yaml for permissions or client.yaml for a VPS plan.",
  "ogni client richiede un nome valido e token_sha256": "each client requires a valid name and token_sha256",
  "usa un token distinto per ogni client": "use a different token for each client",
  "abilita la lettura di infrared-OS-ARCH per l'autoaggiornamento": "grant read access to infrared-OS-ARCH for self-updates",
  "intervallo non valido, ad esempio 5m": "invalid interval, try 5m",
  "intervallo non valido": "invalid interval",
  "nome componente non valido": "invalid component name",
  "indica il percorso assoluto del file di destinazione": "enter the absolute path of the destination file",
  "specifica percorso assoluto e servizio Compose": "specify an absolute file path and a Compose service",
  "specifica un solo servizio systemd, ad esempio api.service": "specify one systemd service, e.g. api.service",
  "specifica -compose-file FILE e -compose-service SERVIZIO": "specify -compose-file FILE and -compose-service SERVICE",
  "Seleziona almeno un client e indica lo SHA-256 della release.": "Select at least one client and provide the release SHA-256.",
  "Nome client non valido o duplicato.": "Invalid or duplicate client name.",
  "Release cambiata. Ricarica il catalogo.": "The release has changed. Reload the catalog.",
  "File della versione non disponibile.": "Release file unavailable.",
  "Indica una build non vuota con nome e versione X.Y.Z.": "Provide a non-empty file with a name and an X.Y.Z version.",
  "La build supera il limite del server.": "The file exceeds the server size limit.",
  "File non disponibile.": "File unavailable.",
  "Archivio non disponibile.": "Release storage unavailable.",
  "Intervallo non valido.": "Invalid range.",
  "Eliminazione non riuscita. Verifica l’archivio della release.": "Deletion failed. Check release storage.",
  "già pubblicata": "Already published.",
  "dimensione o SHA-256 diversi da quelli dichiarati": "Size or SHA-256 does not match the declared value.",
  "pubblicazione fallita": "Publication failed.",
  "Indica una versione X.Y.Z o una stringa vuota per seguire l’ultima.": "Enter an X.Y.Z version or leave it empty to follow the latest version.",
  "Versione non disponibile. Ricarica l’elenco.": "Version unavailable. Reload the list.",
  "Client o componente non presente nel piano.": "Client or component missing from the plan.",
  "Un aggiornamento è già in corso per questo componente.": "An update is already in progress for this component.",
  "Il tipo della release non corrisponde al componente del piano.": "The release type does not match the component in the plan.",
  "download rifiutato, dimensione o SHA-256 diversi dal catalogo": "download rejected, size or SHA-256 differs from the catalog",
  "usa install per una build": "use install for a build",
  "usa load per una immagine Docker": "use load for a Docker image",
};

const errorPatterns = [
  [/^componente non valido per (.+)$/, "invalid component for $1"],
  [/^specifica almeno un componente per (.+)$/, "specify at least one component for $1"],
  [/^abilita la lettura di (.+) per seguire il componente$/, "grant read access to $1 to track this component"],
  [/^versione non valida per (.+), usa X.Y.Z$/, "invalid version for $1, use X.Y.Z"],
  [/^nome duplicato: /, "duplicate name: "],
  [/^destinazione duplicata: /, "duplicate destination: "],
  [/^servizio Compose duplicato: /, "duplicate Compose service: "],
  [/^nessuna release compatibile per (.+)$/, "no compatible release for $1"],
  [/^(.+) deve essere un file regolare$/, "$1 must be a regular file"],
  [/^binario Go non valido: /, "invalid Go binary: "],
  [/^serve un binario infrared per /, "an infrared binary is required for "],
  [/^ID inatteso per (.+) dopo docker load$/, "unexpected ID for $1 after docker load"],
  [/^(.+@.+) installata, attivazione fallita /, "$1 installed, activation failed "],
  [/^configurazione Compose per /, "Compose configuration for "],
  [/^configurazione Compose: /, "Compose configuration: "],
  [/^il servizio (.+) deve usare l'immagine (.+), verifica INFRARED_IMAGE$/, "service $1 must use image $2, check INFRARED_IMAGE"],
];

function diagnostic(error) {
  if (error instanceof TypeError) return tr("connectionLost");
  if (error instanceof SyntaxError) return tr("operationFailed");
  const raw = (error instanceof Error ? error.message : String(error)).trim();
  if (!raw) return tr("operationFailed");
  if (raw === "404 page not found") return language === "it" ? "Risorsa non trovata." : "Resource not found.";
  if (language === "it") return raw;
  // Validation can prefix the message with a client name and a plan entry.
  const prefix = raw.match(/^(?:[\w.-]+(?: · |: ))?(?:(?:builds|images)\[\d+\]: )?/)[0];
  const message = raw.slice(prefix.length);
  if (Object.hasOwn(apiErrors, message)) return prefix + apiErrors[message];
  for (const [pattern, translation] of errorPatterns) {
    if (pattern.test(message)) return prefix + message.replace(pattern, translation);
  }
  return raw;
}
