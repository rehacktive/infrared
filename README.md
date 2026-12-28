# Infrared

[Italiano](README_IT.md)

Infrared distributes files and Docker images to Linux and macOS machines. A single Go
binary runs as either the server or the client. Each client connects to the server
and uses its local configuration to decide which components to track. You can
publish releases locally on the server or grant specific clients permission to
push releases over HTTPS. The optional [web console](#manage-clients-from-the-web-console)
lets you manage client tokens and permissions from the same server.

## Try it locally

You'll need Go 1.24 or later. To work with Docker images, you'll also need the Docker
CLI and access to a Docker daemon. Open three terminals in the project root.

In the first terminal, build Infrared, publish a file, and start the server.

```sh
go build -o infrared .
export INFRARED_TOKEN=local-test-only
echo 'first build' > /tmp/infrared-demo.txt
./infrared publish -file /tmp/infrared-demo.txt demo@1.0.0
./infrared serve
```

In the second terminal, start a client that checks the catalog every five seconds.

```sh
export INFRARED_TOKEN=local-test-only
./infrared list
./infrared install -out ./demo.txt -interval 5s demo
```

In the third terminal, publish a second version.

```sh
echo 'second build' > /tmp/infrared-demo.txt
./infrared publish -file /tmp/infrared-demo.txt demo@1.1.0
```

After the next check, `demo.txt` should contain `second build`. Stop the client with
Ctrl+C. To roll back to the first version, run `./infrared install -out ./demo.txt demo@1.0.0`.

## Set up the server and VPS clients

Build for the target platform. For an x86-64 Linux VPS, run the following command.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o infrared-linux-amd64 .
```

Copy the binary to the VPS as `/usr/local/bin/infrared`. For ARM64, use `GOARCH=arm64`.

### One permissions file for all clients

Run `infrared client-token` once for each VPS or CI job. Save the first line
(`INFRARED_TOKEN=...`) in the VPS's `/etc/infrared/client.env` with file permissions
set to 0600 or in your CI secret store. For CLI use, export the same variable in
your shell. Send only the second line (`token_sha256: ...`) to the server administrator.

On the server, copy [clients.example.yaml](clients.example.yaml) to
`/etc/infrared/clients.yaml`. Replace the placeholders with the generated hashes
and give each client a unique name and token.

```yaml
vps-api:
  token_sha256: "<hash-from-vps-api>"
  read: [api-linux-amd64, assets, infrared-linux-amd64]
ci-api:
  token_sha256: "<hash-from-ci-api>"
  read: [assets, api-linux-amd64]
  write: [api-linux-amd64, api-docker-amd64]
ci-web:
  token_sha256: "<hash-from-ci-web>"
  write: [web-docker-amd64]
```

- `read` lets the client list and download all versions of the listed components.
- `write` lets the client publish new versions of the listed components. Existing releases are immutable.
- Omit a list to deny that operation. Include a component in both lists to grant both permissions.

Use exact catalog names without Docker tags, versions, or wildcards. In this example,
`ci-api` can read and publish the API build, only download `assets`, and only publish
the API image. The catalog for `ci-web` is empty. To enable agent self-updates,
add the platform binary to `read` and set `self_update: true` in the agent's YAML file.

On the server, run `serve` and `publish` under the same user account and point them
at the same data directory. New releases become available immediately. For remote
access, use a certificate valid for the server's DNS name, along with its certificate
chain and private key.

```sh
infrared serve -data /srv/infrared -listen :8443 -cert /etc/infrared/fullchain.pem -key /etc/infrared/key.pem -clients /etc/infrared/clients.yaml
```

If you run an HTTPS reverse proxy on the same host, you can use the default listener
at `127.0.0.1:8080`. On each VPS, set the public server URL and check the catalog.

```sh
export INFRARED_URL=https://infrared.example.org:8443
infrared list
```

The server rereads `clients.yaml` on each request. Remove a client entry to revoke
its access or replace its hash to rotate its token. Use `{}` to revoke all clients.
Unknown tokens return `401`, unauthorized pushes return `403`, and downloads outside
the read list return `404`. If the file becomes unreadable or invalid, the server
blocks reads and remote pushes until you fix it.

Restrict write access to the data directory to operators authorized to deploy
software to the VPS clients. The client checks each download's size and SHA-256
digest against the catalog it receives over HTTPS. It also trusts the server to
supply updates to Infrared itself.

### Manage clients from the web console

The optional console runs on the same address as the API. Its assets are embedded
in the Go binary. To try it locally, use an existing `clients.yaml` or create a
new file containing only `{}`. Generate a separate admin token with
`openssl rand -hex 32`, save it in a password manager and set it as
`INFRARED_ADMIN_TOKEN` in the server environment.

```sh
infrared serve -web -clients ./clients.yaml -data ./data
```

Open [the console](http://127.0.0.1:8080/admin/) and paste the admin token.
For remote access, add `-web` to the HTTPS command above and open `/admin/`.
Restrict this path to administrators if you use a reverse proxy. Reloading the
page signs you out. Client tokens cannot access the admin API.

- Use **Nuovo client** to grant read and write access independently. You can
  add a component by name before its first release.
- Creating a client or selecting **Rigenera token** displays its new token
  once. Set it as `INFRARED_TOKEN` on the client and restart the agent.
  Rotation invalidates the previous token immediately.
- **Salva modifiche** applies permissions on the next request. **Revoca**
  removes the client and invalidates its token. Installation paths, automatic
  updates and service restarts remain in each machine's `client.yaml`.

The server needs write access to the directory containing `clients.yaml`.
Saving atomically replaces the file with mode `0600`, reformats the YAML
and removes comments. Use one server process to edit the file. If another tab saves
first, reload the client list and review its changes before retrying.

### Migrate from readers.yaml and publishers.yaml

Copy the entries from both files into `clients.yaml` and keep their hashes. Rename
`components` to `read` for entries from `readers.yaml` and to `write` for entries
from `publishers.yaml`. If a machine uses two tokens, you can keep both entries
under distinct names. To switch to a single token, combine the lists under its
hash, set `INFRARED_TOKEN` on the client, and unset `INFRARED_PUSH_TOKEN`, which
takes precedence for pushes. Restart the agent if you changed its environment.

Start the server with `-clients` in place of `-readers` and `-publishers`. The
server rejects mixed formats. With `-clients`, it ignores the server's shared token.
Existing deployments can still use the legacy flags or the shared mode shown in
the local demo.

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

## Run one agent per machine

Copy [client.example.yaml](client.example.yaml) to `/etc/infrared/client.yaml` and
customize it for the machine. Keep the token in `INFRARED_TOKEN`. The `server` field
takes precedence over `INFRARED_URL`. If both are unset, the agent connects to
`http://127.0.0.1:8080`.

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

To apply every entry once, including any configured restarts, run
`infrared agent -config /etc/infrared/client.yaml -once`. The command exits with
an error if any entry fails. For continuous updates, run one foreground process.

```sh
infrared agent -config /etc/infrared/client.yaml
```

The agent reads the file at startup and checks all components immediately. Entries
due for a check at the same time share one catalog request. Other components keep
updating even if a build is missing or a download is slow. The agent retries failed
updates at the next scheduled check.

| Field | Behavior |
| --- | --- |
| `name` | Unique catalog name without the `@version` suffix. |
| `version` | Omit to track the highest version. Set a value such as `1.2.0` to keep that version installed or roll back to it. |
| `interval` | Defaults to 5 minutes. Each entry can override the global interval with a positive duration such as `30s`, `2m`, or `1h`. |
| `builds[].out` | Required destination file. The agent resolves relative paths from the directory containing the YAML file. |
| `builds[].exec` | Set to `true` for file permissions of 0755. The default is 0644. |
| `builds[].systemd` | Service to restart after installation. Omit to install the build only. |
| `images[].compose` | Set `file` and `service` to recreate a service. Use `image: ${INFRARED_IMAGE}` in its Compose definition. Omit this section to load the image only. |
| `self_update` | Set to `true` to check for Infrared updates at the global interval. Defaults to `false`. |

The client rejects unknown fields, duplicate names, duplicate destinations, and
multiple images assigned to the same service in the same Compose file. Restart the
agent after editing the YAML file. If you already run periodic commands for individual
components, stop them before the agent takes over those destinations.

## Publish and install builds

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

On each VPS, configure restarts for individual YAML entries or pass the corresponding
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
a file or image, and on rollback. If the file or image is already up to date, the
client skips the action unless a previous attempt failed.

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

Set `self_update: true` in the YAML file to enable agent updates. After replacing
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
ExecStart=/usr/local/bin/infrared agent -config /etc/infrared/client.yaml
Restart=on-failure
RestartSec=15s

[Install]
WantedBy=multi-user.target
```

Set `INFRARED_TOKEN=your-token` in `/etc/infrared/client.env` and set the file's
permissions to 0600. Once the binary and YAML file are in place, start the service
and follow its logs.

```sh
systemctl daemon-reload
systemctl enable --now infrared-agent.service
journalctl -u infrared-agent.service -f
```

After editing the YAML file, run `systemctl restart infrared-agent.service`.

## Run the tests

```sh
go test -race ./...
go vet ./...
```

The tests use temporary servers on localhost and isolated directories. They cover
authentication, version selection, interrupted writes, repeated installations,
rollback, corrupted downloads, periodic checks, YAML validation, concurrent updates,
partial failures, selective restarts, and rejection of invalid self-updates.
