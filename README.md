# Infrared

[Italiano](README_IT.md)

Infrared distributes builds, configuration files, encrypted secrets and Docker
images to Linux and macOS machines with one Go binary. The web console and agents use the server API. SQLite stores clients,
token hashes, permissions and deployment plans. Store releases on local disk with
`-data` or in a private S3 bucket through **Settings → Storage**.

## Try it locally

Use Go 1.24 or later. Docker images also require the Docker CLI and daemon.
In one terminal, build Infrared and start the server. Keep the printed test admin
token private.

```sh
go build -o infrared .
export INFRARED_ADMIN_TOKEN="$(openssl rand -hex 32)"
printf '%s\n' "$INFRARED_ADMIN_TOKEN"
echo 'demo' > /tmp/infrared-demo.txt
./infrared publish -file /tmp/infrared-demo.txt demo@1.0.0
./infrared serve -web
```

Open [the console](http://127.0.0.1:8080/admin/) and sign in with the admin token.
Use the language selector at the top right to switch between **English** and **Italiano**.
The browser remembers your choice. The screenshots use sample data.

1. Click **New client**, choose a name such as `vps-milano` and allow read access to `demo`.

   ![New client vps-milano with read access to the demo file and write access unchecked](docs/screenshots/en/permissions.png)

2. Under **Agent plan**, click **File**, select `demo` and set the destination to `/tmp/infrared-installed.txt`.

   ![Agent plan for demo with the destination file and the default five-minute interval](docs/screenshots/en/agent-plan.png)

3. Click **Create client**. Copy the client token while it is visible.
4. In a second terminal replace `<client-token>` with the client token.

```sh
export INFRARED_URL=http://127.0.0.1:8080
export INFRARED_TOKEN='<client-token>'
./infrared agent -once
cat /tmp/infrared-installed.txt
./infrared agent
```

`-once` applies the plan once and exits with an error if any operation fails.
Without that flag a single process manages all components. Press Ctrl+C to stop it.

## Server and remote access

The first startup creates `./data/infrared.db` with mode 0600. Set `-db FILE` to
choose a different location. Keep both the database and releases on persistent storage
with access limited to the server user. Back up both while the server is stopped.

Set a stable, dedicated `INFRARED_ADMIN_TOKEN` of 64 lowercase hex characters on the
server. Keep it in a secret manager. `-web` enables the console and admin API.
`-admin-api` enables just the admin API. With both flags omitted, clients can
still use the permissions saved in SQLite.

Binding outside localhost requires HTTPS and a valid certificate. Alternatively,
place an HTTPS reverse proxy in front of `127.0.0.1:8080`. Restrict access to
`/admin/`. Administrators control the files installed and services restarted
on each VPS. Grant agents only the privileges they need.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o infrared-linux-amd64 .
infrared serve -web -data /srv/infrared -listen :8443 -cert /etc/infrared/fullchain.pem -key /etc/infrared/key.pem
```

### Store releases on S3

Infrared starts with local disk storage under `./data`. Once you have set
`INFRARED_ADMIN_TOKEN`, start the console from your Infrared directory.

```sh
infrared serve -web
```

1. Open **Settings → Storage**, select **Amazon S3** and enter an existing private
   bucket and region. **Advanced options** holds the prefix, endpoint and path-style
   addressing for compatible providers.
2. Choose the [S3 credentials](#configure-s3-credentials-in-the-console) to use. Click **Save and test connection**. Infrared saves the destination in SQLite,
   checks bucket access and compares active versions with existing objects. Review
   any conflicts or failures using the version list and server logs.

   ![Bucket check with eight versions to copy and local disk still active](docs/screenshots/en/storage.png)

3. If any versions are missing, click **Start migration**. You can leave the page
   and return to **Settings** to follow the transfer.
4. Once all versions are verified, click **Activate storage** and confirm. Uploads
   and deletions pause during the final check. Downloads continue. If the check
   finds new source versions, repeat the migration before activating the destination.

#### Migrate from S3 to disk or another bucket

The console uses the **active storage** on the right as its source. SQLite keeps
the proposed destination separate. In **Settings → Storage**, choose a destination.

- **Local disk** restores releases under the server’s `-data` directory. Click
  **Compare with local disk** to find missing versions, including any versions
  published while S3 was active.
- **Amazon S3** lets you select another bucket or prefix. Enter its settings and
  click **Save and test connection**. Each bucket can use its own credentials
  and endpoint. The server stages one missing file at a time in `TMPDIR`.

![Comparison between active S3 storage and another bucket with eight versions to copy](docs/screenshots/en/transfer.png)

Click **Start migration** to copy missing versions. Infrared preserves the payload,
original release JSON, component type and Docker image metadata. Secrets retain
their original ciphertext. Infrared checks size, SHA-256 and metadata for each
name and version. If interrupted, rerun the comparison and migration. Infrared
verifies existing copies and reports conflicts without overwriting them.

Click **Activate storage** when every version has been verified. Other versions
already present at the destination also appear in the catalog. The source copy stays
available and all clients switch immediately. Versions are Infrared releases
identified by `name@X.Y.Z`. Provider-specific S3 object history, permissions and
bucket settings stay with the provider. SQLite retains clients, plans and status
on the server.

#### Configure S3 credentials in the console

Open **Settings → Storage → Amazon S3**. Under **S3 credentials**, choose
**Enter new keys** and fill in **Access Key ID** and **Secret Access Key**.
For temporary credentials, include the **Session Token**. Replace temporary
credentials here when they expire. The server can use these keys without
AWS environment variables.

![S3 access key, secret key and optional session token fields](docs/screenshots/en/storage-keys.png)

Click **Save and test connection**. The console clears the fields and selects
**Saved keys**. Reuse the saved keys for the same endpoint or choose **Enter new
keys** to replace them. After verification, click **Activate storage** to apply
the new credentials. Until then the active store keeps using its previous
credentials. If you change endpoints, enter keys for the new service.

Infrared encrypts credentials in SQLite using age. On first save it generates
a private key alongside the database, for example `./data/infrared.db.s3.key`.
Keep a protected copy of this file with your database backup. Permissions must
be `0600` or `0400`. The console and API indicate whether keys are saved.
Local commands using credentials from SQLite also need read access to the key file.

Choose **Server credentials** to use an IAM role, AWS profile or environment
variables. Commands with explicit S3 flags also use the [AWS SDK for Go
configuration](https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-gosdk.html).
Agents continue to use Infrared tokens.

#### Use saved settings from the CLI

After saving the destination, you can also check or copy versions from the shell.
`migrate-s3` reads the saved destination. `serve` and `publish` use the active store.
Activate S3 in the console after verification.

```sh
infrared migrate-s3 -dry-run
infrared migrate-s3
infrared publish -file ./dist/api api-linux-amd64@1.2.0
```

Use the server working directory or pass the same `-data` and optional custom
`-db` paths. Explicit S3 flags take precedence for that invocation. If your server
already uses `-s3-bucket`, click **Save active configuration** to import its settings
into SQLite. Omit S3 flags at the next startup to manage storage in the console.

#### Explicit options for scripts and CI

```sh
export AWS_REGION=eu-west-1
infrared serve -web -data /srv/infrared -s3-bucket example-infrared -s3-prefix prod
```

Upload through the console or use `infrared push` as usual. The server checks
permissions and streams downloads from S3. Agents only need their Infrared
token. To publish directly from a machine with bucket access, use the same S3
options.

```sh
infrared publish -s3-bucket example-infrared -s3-prefix prod -file ./dist/api api-linux-amd64@1.2.0
```

For a compatible provider, add `-s3-endpoint https://s3.example.org` and
`-s3-path-style` if the provider puts the bucket name in the path. Set
`-s3-region` to override the region. Endpoints require HTTPS except on
loopback. The service must support [conditional writes](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html)
including multipart completion, and conditional deletes with `If-Match`.

- Grant `s3:ListBucket` on the bucket and `s3:GetObject`, `s3:PutObject`,
  `s3:DeleteObject` and `s3:AbortMultipartUpload` on objects under the prefix.
- The example stores the file at `prod/api-linux-amd64/1.2.0/blob` with release
  metadata attached to the object. Preserve `prod/api-linux-amd64/.infrared-type`
  too. It records the component type even after all versions are deleted.
  Secret payloads arrive encrypted.
- SQLite stays under `-data` or at `-db`. Back up both the database and S3 prefix,
  including object metadata. The server stages each upload in temporary storage
  during validation. Allow enough space in `TMPDIR` for concurrent uploads.
- Each server uses one release store. Enabling S3 displays the catalog under
  the chosen prefix. Existing local releases stay on disk.

#### Migrate all local releases to S3

Point `-data` at the directory containing the component folders. Use the same
bucket, prefix and region that you plan to pass to `serve`. Pause publication
and deletion while copying to keep the catalog stable.

```sh
export AWS_REGION=eu-west-1
infrared migrate-s3 -data /srv/infrared -s3-bucket example-infrared -s3-prefix prod -dry-run
infrared migrate-s3 -data /srv/infrared -s3-bucket example-infrared -s3-prefix prod
```

With `-dry-run`, Infrared checks the local releases and compares any existing S3
objects. Omit the flag to copy all missing versions. Each copy preserves the
original file and `release.json` metadata, including SHA-256, size, Docker tag
and image ID, Secret type and password protection. Secrets retain their original
ciphertext and recipients.

The command checks local size and SHA-256 and reads back the S3 objects to
verify their contents and metadata. A dry run also downloads existing objects
for verification. To resume, run the same command again. Infrared skips identical
versions and reports conflicts by name and version, preserving both copies. It
continues with other versions and exits with a failure status if any check or
transfer fails.

For a flags-only setup, once the summary shows zero errors, restart `infrared serve` with the same S3
options. Keep the original `-data` and optional `-db` paths to reuse SQLite.
Local release files stay on disk.

## Permissions and deployment plans

- The **Permissions** tab grants independent read and write access by component name, even
  before the first release. Each client needs at least one grant. Write allows new
  releases. Read grants catalog and download access. A CI client can have write
  access only and an empty plan.
- **Agent plan** selects the files and images to track from readable components.
  Use absolute paths on the VPS. Leave the version blank for the latest release,
  or choose a suggested release or type `X.Y.Z` to pin it. Each component can override the default
  five-minute interval and request a restart.
- **Save changes** saves the changes in one transaction. Permissions take effect on
  the next request. **Revoke** removes a client. **Rotate token** invalidates
  the previous token. Update the environment on the VPS and restart its agent.
- Set `INFRARED_URL=https://infrared.example.org:8443` and `INFRARED_TOKEN`
  on each VPS and run `infrared agent`. The agent fetches its plan on startup and
  every 30 seconds. Set `-poll 15s` to change this. An unchanged plan keeps existing
  schedules. Version-only edits preserve running jobs and other components'
  schedules. Other plan changes restart the jobs. An empty
  or unavailable plan pauses updates while polling continues. Installed files remain
  on the VPS.

## Client status

Select a client and open **Status**. The console refreshes every 15 seconds
without changing unsaved edits. Last contact is the server time of the latest
authenticated request, including one-off commands and CI. A client is **Online**
for three polling intervals after contact, with a minimum of 90 seconds, then
**Offline**. **Never connected** means no requests have been recorded for that client.

**Installed** shows the last version confirmed by checking the local file or
Docker image. Failed downloads preserve the previous version. A failed systemd
restart or Compose recreation shows the installed version alongside the activation
error. The history retains the last 20 failures per client, even after recovery.

![Client status for vps-milano showing the last contact, installed build and Docker image, and a previous Compose error](docs/screenshots/en/status.png)

Upgrade and restart both the server and agents. SQLite adds the tables on startup.
Older clients update last contact but cannot report versions or errors. If a
report cannot reach the server, check the local logs. Revoking a client also
removes its history.

### Update or roll back a single file or image

In **Clients → Status**, click **Update now** on the component row.
**Version to install** lists compatible releases on the server and
defaults to the current plan.

- To roll back from `2.0.0` to `1.0.0`, select `1.0.0`, verify the client
  and versions, then click **Confirm rollback**.
- Selecting a numbered version pins that component on that client, even if you
  select the latest release. Scheduled checks continue to verify that version.
- To resume automatic upgrades, select **Follow the latest version** and click
  **Save and update**.

![Rollback confirmation for api-linux on vps-milano from 2.0.0 to 1.0.0, with a restart of api.service](docs/screenshots/en/rollback.png)

The server saves the plan and the request in one transaction. The selection
persists even if the immediate request expires or installation fails. The agent
follows the component's systemd or Docker Compose rules. Rolling back a file
or image leaves application data unchanged.

The row shows progress and the result. Duplicate requests are combined.
If the agent is offline, the request stays queued for 10 minutes. Run
`infrared agent` continuously without `-once` to receive requests. The agent
opens an outbound HTTP request and renews it every 25 seconds. The VPS needs
no inbound ports. If you use a reverse proxy, set its read timeout above 25 seconds.

## Files and versions

Open **Files and versions** next to **Clients**. The catalog initially shows the
latest version of each component. Click **Previous versions** on a component to
expand its history, then **Hide previous versions** to collapse it. Totals include
all versions that match the filters.
Search by name, version, Docker tag or SHA-256. Open **Details** to copy the digest
and see which plans request that version. This reflects releases on the server.
Installed versions on each VPS may differ.

![Release catalog with the api-linux file, web-docker image and api-prod-token Secret](docs/screenshots/en/catalog.png)

Use **Upload file** or **New version** to publish a file. Use
`infrared push -image` for Docker images. You can download any file or Docker
archive. The trash button permanently removes only the confirmed version and
leaves plans unchanged. Check pinned plans before deleting. Removing the latest
release may roll agents back to the previous version. To keep a copy, download it
before deleting it.

### Configuration files and Secrets

Upgrade the server and agents before using **Secret**. Choose the type on the
first upload. Ordinary files can contain plaintext and default to mode `0644`.
Use HTTPS for remote transfers.

For a configuration file such as `app.yaml`, choose **Upload file → File** and
name the component `api-config`. Grant the client read access, then select
**Agent plan → File**. Set the destination to `/etc/api/app.yaml` and leave
**Executable** unchecked. To restart the service after a change, enter
`api.service` in the systemd field.

For tokens, API keys and configuration files containing credentials, choose a
**Secret** mode. The browser or CLI encrypts the file with [age](https://github.com/FiloSottile/age)
before upload. The server stores ciphertext. Each component keeps its original mode
across versions. Use a new name to change modes.

#### Password Secrets for manual downloads

In **Files and versions → Upload file**, choose **Secret · Password**. Select a
plaintext file, enter a component name and version, choose a long, unique password,
confirm it and click **Publish**. The browser encrypts the file locally. Use HTTPS
or localhost for browser encryption.

![Uploading a password-protected Secret with password confirmation](docs/screenshots/en/password.png)

Click the download icon on a version, enter that version’s password and choose
**Decrypt and download**. The browser saves plaintext after checking file integrity.
Protect your download directory. Share the password over a separate channel.

![Entering the password to decrypt and download the file locally](docs/screenshots/en/decrypt.png)

From the CLI, use a token with write access to push and one with read access to
download. Both commands prompt for the password in the terminal with echo disabled.
Uploads also require confirmation.

```sh
infrared push -secret token.txt -password support-token@1.0.0
infrared download -out ./token.txt support-token@1.0.0
```

Omit `@1.0.0` to download the latest version. The CLI writes the result with
mode `0600` and preserves the destination if the password is wrong or the file
is damaged. For local publication use `infrared publish -data /srv/infrared -secret token.txt -password support-token@1.0.0`.

The console and CLI use binary age with scrypt. The password stays on your device.
Infrared cannot recover a lost password. Read access grants access to the
encrypted file. Password Secrets support manual downloads only. Agent plans and
installation requests exclude them. For API uploads send ciphertext with
`X-Infrared-Type: secret-password`. The catalog marks these releases with
`"secret": true` and `"password_protected": true`.

#### VPS key Secrets for automatic updates

1. Create a client for each VPS with its own token. In **Permissions**, grant read
   access to the component, for example `api-prod-token`. You can add the name before
   publishing the first version.
2. Start `infrared agent` on each VPS with `INFRARED_URL` and `INFRARED_TOKEN`.
   On first startup it generates an age key pair and registers only its public key
   with the server. Running `infrared agent -once` also registers a key with an empty plan.
3. Open **Clients → Status → Public age key**. Check the key against the one printed
   in the agent logs, particularly after reinstalling a machine.
4. Open **Files and versions → Upload file → Secret · VPS keys**. Enter the component
   name and version. Check the target VPSs and select the plaintext file. Offline
   VPSs with registered keys and read access are eligible. Use the refresh button
   to pick up newly started agents.

![Selecting two VPSs using public age keys registered by the agents](docs/screenshots/en/secret.png)

The browser checks the selected keys and permissions again before encrypting
locally and publishing. Review the selection if any key or permission changes.
The recipients apply to this version. Permissions control ciphertext downloads.
The agent plan determines the destination and service restart.

Open **Add other public keys** to include external recipients. For a file already
encrypted in binary age format, leave both the selection and extra keys empty.

To encrypt from the CLI, set `VPS_RECIPIENT` to the public key. Use a separate
`-r` argument for each additional recipient. With write access to `api-prod-token`,
run the following commands.

```sh
age -r "$VPS_RECIPIENT" -o token.age token.txt
infrared push -secret token.age api-prod-token@1.0.0
```

Alternatively, upload `token.age` in **Files and versions → Upload file → Secret · VPS keys**
or run `infrared publish -data /srv/infrared -secret token.age api-prod-token@1.0.0`
on the server. Both upload APIs accept `X-Infrared-Type: secret`. The catalog
marks these releases with `"secret": true`. Reserve a separate component name
for each Secret. The type persists even after deleting all its versions.

**Private key storage and VPS replacement.** The agent reuses an existing
`/etc/infrared/age.key`. On first startup as root, it creates the key there with
mode `0600`. If that file is missing and the agent runs as a regular user, the
default location is the user's configuration directory, typically
`~/.config/infrared/age.key` on Linux. To choose a persistent path, set
`INFRARED_AGE_KEY_FILE=/path/to/vps.key` in `/etc/infrared/client.env`. Use a native
age identity without a passphrase and with mode `0600` or `0400`. Keep a private
backup for recovery. Give each VPS a distinct identity.

The server pins the first registered key to the client. To replace it, choose
**Rotate token**, set the new token on the VPS and restart the agent.
When the key changes, publish a new version encrypted for the new recipients.
Existing releases still require the original private keys.

In **Agent plan → Secret**, choose
`api-prod-token`, set the plaintext destination to `/etc/api/token` and enter
`api.service` to restart the service after installation. If you previously used
`/etc/api/token.age`, update the destination and configure the service to read
the decrypted token directly.

![Agent plan with the destination of the Secret and the systemd service to restart](docs/screenshots/en/secret-plan.png)

The agent checks the ciphertext size and SHA-256, then decrypts it on the VPS.
Once the integrity check succeeds, the agent atomically replaces the destination
file with mode `0600`. The user running the agent owns the file. If decryption
fails, the previous file stays in place and the service keeps running. If the
contents and permissions already match, the agent only retries a pending restart.

If `api.service` runs under a different user, you can use [systemd LoadCredential](https://www.freedesktop.org/software/systemd/man/latest/systemd.exec.html#LoadCredential=)
in its unit file. The process reads the token from `$CREDENTIALS_DIRECTORY/api-token`.

```ini
[Service]
LoadCredential=api-token:/etc/api/token
```

For rotation, issue a fresh token, encrypt it for the current recipients, publish a new version
and revoke the old token at its provider. Removing read access blocks future
downloads. Previously downloaded copies remain on the clients.

### Install a release on multiple clients

1. In **Files and versions**, click **Install** on the desired release row.
2. Select one or more clients. You can filter by name and select all visible
   clients. Each client needs read access and a matching file or image in
   **Agent plan**. Its own destination and restart settings are preserved.

   ![vps-milano and vps-roma selected for rollback to api-linux 1.0.0. The CI client lacks read access.](docs/screenshots/en/install.png)

3. Click **Review selection**, check the rollbacks and confirm with **Install on N clients**.

The server pins the version and queues all requests in one transaction.
If any target is invalid, all plans remain unchanged. Connected agents work in
parallel and each installation succeeds or fails independently. Offline agents
apply the saved plan when they reconnect. Track results in the dialog or in
**Clients → Status**. Select **Follow the latest version** on an individual client
to resume automatic upgrades.

## API

Send `Authorization: Bearer <token>` with each request. For client and plan changes
or manual update requests, send
`If-Match` with the latest quoted `ETag` from `GET /admin/api/clients`.
To delete a release, send its quoted SHA-256 in `If-Match` instead.
If the server returns `412`, reload the state before retrying. Configuration
requests have a 1 MiB body limit. File uploads use `-max-push-bytes`.

To compare active storage with disk, send `{"target":"disk"}` to `POST /admin/api/storage/check`. For storage operations, send the revision from `GET /admin/api/storage` in `If-Match`. For example, check a destination with `{"target":"s3","s3":{"bucket":"example-infrared","region":"eu-west-1"}}`. Poll the same GET until `running` is false.

To set credentials in the API, include a top-level `credentials` object alongside
`s3` in `POST /admin/api/storage/check`. For `mode: keys`, send `access_key_id`,
`secret_access_key` and an optional `session_token`. Send `{"mode":"saved"}`
to reuse saved keys or `{"mode":"server"}` to use the server credential chain.
The status reports `saved_keys` for the proposed destination and `active_keys`
for the active store.

| Method and path | Token | Operation |
|---|---|---|
| `GET /admin/api/storage` | Admin | Storage settings, verification and migration progress, revision |
| `POST /admin/api/storage/check` | Admin | Save a destination and check the catalog in the background |
| `POST /admin/api/storage/migrate` | Admin | Copy and verify missing versions from active storage |
| `POST /admin/api/storage/activate` | Admin | Repeat verification and activate the destination |
| `POST /admin/api/storage/adopt` | Admin | Save the running server’s S3 flags in SQLite |
| `GET /admin/api/clients` | Admin | Clients, permissions, plans, catalog and revision |
| `GET /admin/api/status` | Admin | Client activity, registered `age_public_key`, installed versions, errors and manual updates |
| `POST /admin/api/clients/{name}/updates/{component}` | Admin | Update one component with an optional version, returns `202` and the current `ETag` |
| `POST /v1/updates/next` | Client | Wait up to 25 seconds for a request for the current plan (`X-Infrared-Plan`) |
| `POST /v1/status` | Client | Report a check or update result for the authenticated client |
| `POST /admin/api/clients` | Admin | JSON action on one client |
| `POST /admin/api/import` | Admin | Import legacy permissions into an empty database |
| `POST /admin/api/clients/{name}/import` | Admin | Import one VPS plan |
| `GET /admin/api/releases` | Admin | List every release and associated plans |
| `GET /admin/api/releases/{name}/{version}` | Admin | Download a version |
| `POST /admin/api/releases/{name}/{version}/install` | Admin | Pin the release and request installation on the selected clients |
| `PUT /admin/api/releases/{name}/{version}` | Admin | Upload a file or encrypted Secret |
| `DELETE /admin/api/releases/{name}/{version}` | Admin | Delete a version |
| `POST /v1/age-key` | Client | Register `{"age_public_key":"age1…"}` for the authenticated client. Returns `204` for the same key and `409` for a different one |
| `GET /v1/config` | Client | Only the plan associated with this token |
| `GET /v1/releases` | Client | Filtered catalog |
| `GET /v1/files/{name}/{version}` | Client | Download |
| `PUT /v1/files/{name}/{version}` | Client | Push |

For a group installation, send `{"clients":["vps-01","vps-02"],"sha256":"<sha256>"}`
to the release's `/install` endpoint with the catalog digest and the clients'
`If-Match` header. The `202` response includes the updated `ETag` and a request
keyed by each client name. Match the IDs in `GET /admin/api/status` to track results.

For a single-client manual update, send `{"version":"1.0.0"}` to pin a release,
`{"version":""}` to follow the latest, or an empty body to keep the current plan.
Use the response `ETag` for the next edit. An incompatible release or a pending
request for a different version returns `409`.

Example JSON request to create a client and its deployment plan.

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

Use `action: update` with `name`, `read` and `write` to replace permissions.
Omit `config` to keep the current plan. Use `action: plan` with `name` and
`config` to replace only the plan. Use `config: {}` to clear it. The actions
`rotate` and `delete` require a name. Only `create` and `rotate` return a
`token`. Unknown tokens receive `401`, forbidden pushes `403` and unauthorized
downloads `404`.

## Migrate from YAML

The `serve -clients`, `-readers`, `-publishers` and `agent -config` flags and the
server's shared token have been retired. YAML files are only used for import.

1. Start the server with `-web`. With no clients configured, choose **Import clients.yaml**
   and select a [unified permissions file](examples/clients.example.yaml). Existing hashes remain
   valid. For the two older files, first convert `components` to `read` or `write` and
   ensure names and tokens are distinct. If you shared one token, create a client per VPS.
2. Select **Agent plan → Import client.yaml** for each VPS. Upload its
   [legacy plan](examples/client.example.yaml) using absolute paths. Import replaces the plan
   after confirmation and ignores the `server` field. Both import APIs take raw YAML
   in the request body.
3. Upgrade the binary and systemd unit on each VPS, set the URL and token, and
   restart the agent without `-config`. Stop any periodic commands managing the
   same destinations.

## Push releases from authorized clients

On `ci-api`, load `INFRARED_TOKEN` into the environment and run either command.

```sh
export INFRARED_URL=https://infrared.example.org:8443
infrared push -file ./dist/api api-linux-amd64@1.2.0
infrared push -image api:1.2.0 api-docker-amd64@1.2.0
```

The client stages one copy of the file or Docker archive in its temporary directory.
The server checks the size and SHA-256 digest before adding the release to the
catalog. Existing versions are immutable (`409 Conflict`). Each upload defaults to
a 10 GiB limit. Set `-max-push-bytes` on `serve` to change it. If you use a reverse
proxy, allow `PUT /v1/files/{name}/{version}` and the required upload size.

## Publish and install files

On the server, publish a single file, such as an executable or an archive.

```sh
infrared publish -data /srv/infrared -file ./dist/api api-linux-amd64@1.2.0
```

On the VPS, install a specific version or follow new releases.

```sh
infrared install -exec -out /opt/api/api api-linux-amd64@1.2.0
infrared install -exec -out /opt/api/api -interval 5m api-linux-amd64
```

Place options before the component name. Each `X.Y.Z` release is immutable. The
client compares versions numerically, so 1.10.0 follows 1.9.0. To pin a version
or roll back, stop the periodic check and specify `@X.Y.Z`.

The client checks the local file before downloading a replacement. It installs the
new file with an atomic rename in the same directory. File permissions default to
0644 and change to 0755 with `-exec`. Archives stay packed. A running service picks
up the new executable when it restarts.

## Publish and load Docker images

On the server, publish a tagged local image. Use a distinct catalog name for each
platform and choose images compatible with the target machines.

```sh
infrared publish -data /srv/infrared -image api:1.2.0 api-docker-amd64@1.2.0
```

On the VPS, load the image once or follow new releases.

```sh
infrared load api-docker-amd64@1.2.0
infrared load -interval 5m api-docker-amd64
```

Infrared uses `docker image save` and `docker image load`. The client compares the
image ID for the local tag with the published ID and stores the archive in the
temporary directory during the transfer. Running containers keep using the previous
image until you recreate them.

## Configure automatic restarts per component

Configure restarts for individual plan entries or pass the corresponding
options to `install` or `load`.

### Restart a systemd service

```sh
infrared install -exec -out /opt/api/api -systemd api.service -interval 5m api-linux-amd64
```

After replacing the file, Infrared runs `systemctl restart` on the specified unit.
The service must already exist, and the client user must be able to restart it
without an interactive prompt. This command also starts a stopped service.

### Recreate a Docker Compose service

In the project's Compose file, such as `/opt/stack/compose.yaml`, use the
`INFRARED_IMAGE` variable for the service you want to update. When running Compose,
Infrared sets this variable to the full image reference published on the server,
such as `api:1.2.0`.

```yaml
services:
  api:
    image: ${INFRARED_IMAGE:?Set INFRARED_IMAGE}
```

```sh
infrared load -compose-file /opt/stack/compose.yaml -compose-service api -interval 5m api-docker-amd64
```

The client checks the loaded image ID and uses `docker compose config` to verify
that the selected service uses the published tag. It then runs
`up -d --no-deps --force-recreate --no-build --pull never api`. Compose can also
create the service on the first run. When running Compose manually, set
`INFRARED_IMAGE` in your shell or in the project's `.env` file.

### When restarts run and how retries work

Infrared runs the configured action on the first installation, whenever it replaces
a file or image, and on rollback. For Compose, the agent remembers the tag and ID
of the last image it activated. If either changes, it recreates the service even
when the image is cached. Without that record the first manual update recreates
the service. Otherwise, an unchanged file or image only triggers a retry after failure.

If the restart or recreation fails, the client keeps the update and records its
SHA-256 digest under `infrared/` in the user's cache directory. The agent and
commands running with `-interval` retry the action at the next check. A one-time
command returns an error. To retry, run the same command with the same user and cache.

## Update Infrared

By convention, Infrared looks for releases named `infrared-GOOS-GOARCH`. Build
from the module root with `go build .` or use the Linux build command above.
Publish a binary for each target platform on the server.

```sh
infrared publish -data /srv/infrared -file ./infrared-linux-amd64 infrared-linux-amd64@1.1.0
```

Enable **Update Infrared** in the plan and grant read access to the matching binary. After replacing
its binary, the agent waits for active jobs to finish and restarts with the same
arguments. With `-once`, it exits after installation. To update the client manually,
run `infrared self-update`.

The user running Infrared needs write access to the binary's directory. Infrared
checks the program path, operating system, and architecture in the Go build metadata
before replacing the file. In periodic mode, the updater restarts itself. Other
Infrared processes pick up the new version the next time they start.

Infrared compares the contents of the local binary with the highest release on
the server. Publish the version you currently run before enabling updates to avoid
rolling back to an older build.

## Run the agent as a systemd service

Create one unit per VPS at `/etc/systemd/system/infrared-agent.service`. The
`infrared` user needs permission to write to the build destinations, restart the
selected services, and access Docker and the Compose files for the configured images.

```ini
[Unit]
Description=Infrared - Update builds and Docker images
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

Set `INFRARED_TOKEN` and `INFRARED_URL` in `/etc/infrared/client.env`, one per line. Use mode 0600. Start the service and follow its logs.

```sh
systemctl daemon-reload
systemctl enable --now infrared-agent.service
journalctl -u infrared-agent.service -f
```

After changing the environment, run `systemctl restart infrared-agent.service`.

## Project layout

Build from the module root. The entry point in `main.go` calls `internal/app`,
which handles CLI commands, HTTP routes, permissions and SQLite.

- `internal/agent/` runs the client, installs releases and restarts services.
- `internal/storage/` manages local releases, S3 and migrations.
- `internal/protocol/` defines the data and validation rules shared by the server and agents.
- `internal/secrets/` handles age identities and encrypted file headers.
- `web/` contains the console and its embedded assets.
- `examples/` contains sample YAML files for importing clients and deployment plans.

### Rebuild the browser age library

The Go binary embeds `web/age-worker.js`. After changing `scripts/age/worker.js`,
rebuild the worker with Node.js and npm from the repository root.

```sh
npm ci --prefix scripts/age
npm --prefix scripts/age run build
go build .
```

## Run the tests

```sh
go test -race ./...
go vet ./...
```

The tests use temporary servers on localhost and isolated directories. They cover
authentication, version selection, interrupted writes, repeated installations,
rollback, corrupted downloads, periodic checks, YAML import, SQLite persistence, concurrent updates,
partial failures, selective restarts, and rejection of invalid self-updates.

The bucket-to-bucket test creates and removes a second temporary bucket. The integration test expects an isolated local S3 service with an existing
`infrared-test` bucket and dummy access and secret keys both set to `test`.

```sh
INFRARED_TEST_S3_ENDPOINT=http://127.0.0.1:9000 go test -race -run TestS3 -count=1 ./...
```
