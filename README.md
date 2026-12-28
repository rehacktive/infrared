# Infrared

[Italiano](README_IT.md)

Infrared distributes files and Docker images to Linux and macOS machines. A single Go
binary runs as either the server or the client. Each client connects to the server
and uses its local configuration to decide which components to track. You can
publish releases locally on the server or grant specific clients permission to
push releases over HTTPS.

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

Generate a random read token once with `openssl rand -hex 32`. Set `INFRARED_TOKEN`
to the same value on the server and on each client that downloads releases.

On the server, run `serve` and `publish` under the same user account and point them
at the same data directory. New releases become available immediately. For remote
access, use a certificate valid for the server's DNS name, along with its certificate
chain and private key.

```sh
infrared serve -data /srv/infrared -listen :8443 -cert /etc/infrared/fullchain.pem -key /etc/infrared/key.pem
```

If you run an HTTPS reverse proxy on the same host, you can use the default listener
at `127.0.0.1:8080`. On each VPS, set the public server URL and check the catalog.

```sh
export INFRARED_URL=https://infrared.example.org:8443
infrared list
```

Every client with the token can read the entire catalog. Restrict write access to
the data directory to operators authorized to deploy software to the VPS clients.
The client checks each download's size and SHA-256 digest against the catalog it
receives over HTTPS. It also trusts the server to supply updates to Infrared itself.

## Push releases from authorized clients

Remote publishing is disabled by default. The server uses `INFRARED_TOKEN` for
catalog access and downloads. Each publishing client gets a separate push token
and an explicit list of catalog names it can publish, including any Infrared
self-update binaries you choose to grant it.

On each publishing client, run `infrared push-token` once. Save the first line
(`INFRARED_PUSH_TOKEN=...`) in the client's private environment file or CI secret
store. Send the second line (`token_sha256: ...`) to the server administrator.
Anyone holding the secret can publish the listed components.

On the server, create `/etc/infrared/publishers.yaml`. Replace each placeholder
with the corresponding hash. Each top-level key identifies a publisher in the
server logs. Use exact component names without versions or wildcards.

```yaml
ci-api:
  token_sha256: "<hash-from-ci-api>"
  components: [api-linux-amd64, api-docker-amd64]
ci-web:
  token_sha256: "<hash-from-ci-web>"
  components: [web-docker-amd64]
```

Start the server with the permissions file and the existing read token.

```sh
infrared serve -data /srv/infrared -listen :8443 -cert /etc/infrared/fullchain.pem -key /etc/infrared/key.pem -publishers /etc/infrared/publishers.yaml
```

On `ci-api`, load `INFRARED_PUSH_TOKEN` into the environment and run either command.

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

To revoke a client, remove its entry. To rotate a token, replace its hash. Use
`{}` to revoke all clients. The server rereads the file at the start of each push.
If the file becomes invalid, the server rejects new uploads and continues serving
downloads. A missing or invalid token returns `401`, and a valid token without
permission for the requested component returns `403`.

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
