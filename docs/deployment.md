# Deployment

How to run isola on a server instead of a laptop. Start from the Compose stack in [Getting started](getting-started.md), then add TLS, size the host and change a few settings.

## Run detached

```bash
docker compose up --build -d
docker compose logs -f
```

The stack has one long-running service, `isola`, which serves the UI, API and WebSocket relay. A second service, `browser-node-electron`, builds the `isola-browser:electron` image and exits. `isola` needs access to `/var/run/docker.sock` to start session containers.

## Run without Compose

[`scripts/install.sh`](../scripts/install.sh), or a binary you build yourself, runs the control plane directly on the host. You then need the following.

**The `docker` CLI on `PATH`.** isola runs `docker run`, `docker inspect`, `docker rm` and `docker ps`, so the CLI must be installed and usable by the user running isola. The daemon alone is not enough. If the CLI is missing, the log shows `orphan sweep: docker ps failed error="exec: \"docker\": executable file not found in $PATH"`.

**Access to the Docker socket.** The user running isola must be able to use `/var/run/docker.sock`. Run `sudo usermod -aG docker "$USER"`, then log out and back in. The installer's systemd unit runs as `User=isola` and adds that user to the `docker` group for you.

**The `browser-net` network.** Session containers start with `--network browser-net`. The name is fixed, and isola does not create the network. Compose creates it; for a binary install, create it once:

```bash
docker network create --driver bridge \
  --opt com.docker.network.bridge.enable_icc=false \
  --opt com.docker.network.bridge.enable_ip_masquerade=true \
  browser-net
```

`enable_icc=false` stops session containers from talking to each other. When the backend runs on the host, it cannot limit the stream and CDP ports to its own address, so this network setting is what keeps sessions apart (see the `could not resolve backend browser-net IP` warning in [Troubleshooting](troubleshooting.md)). If `docker network create` fails with `numerical result out of range`, a bridge name you set is longer than Linux's 15-character limit for interface names. Remove that option or use a shorter name.

**The session image.** Each release publishes the sandbox image next to the binary. The installer:

1. pulls `ghcr.io/dm0xa/isola-browser:v<version>`, the tag that matches the installed binary (they must match because both sides share the ISOL wire header and the adaptive bitrate ladder)
2. falls back to `ghcr.io/dm0xa/isola-browser:electron` if that fails
3. tags the result as `isola-browser:electron`

It does this on every run, even when `isola-browser:electron` already exists, so an image from an older release is not kept by mistake. Only if both pulls fail does it keep the local image, with a warning that it may not match.

To build the image yourself for this architecture, run `sudo docker build -t isola-browser:electron -f ./browsers/browser-node-electron/Dockerfile ./browsers` (or `just build-browser-node-electron`). An arm64 image will not run on an x86-64 server, so build on the target host or copy over an image built for it.

- `ISOLA_BROWSER_IMAGE_REMOTE` pins one exact image reference. An empty value skips the registry, and the installer builds from a source checkout if there is one.
- `ISOLA_BROWSER_IMAGE` launches an image with a different name.

**A writable `ISOLA_DATA_DIR`.** If the user running isola cannot write to it, the session snapshot is skipped.

When installed as a service, the installer writes the environment to `<install dir>/isola.env`. The default install directory is `/opt/isola`, or `~/.isola` if the user cannot write to `/opt/isola`. The systemd unit reads the file through `EnvironmentFile`. The macOS LaunchAgent copies its values into `EnvironmentVariables`, so run the installer again after editing it. Set `ISOLA_DATA_DIR`, `ISOLA_SESSION_*` and other settings there.

To switch to Compose later: the stack creates its own `browser-net`, so if the installer already created one, remove it first (`docker network rm browser-net`) and let Compose recreate it.

isola listens on all network interfaces. On a host with a public IP, put it behind a reverse proxy (below) or block the port in the host or cloud firewall, and require a token to create sessions with `ISOLA_API_TOKEN`.

### Manual install

The installer only runs `curl`, `tar` and `docker`, so you can do the same steps by hand. This is useful when you do not want to pipe a script into a shell (hardened servers, CI, read-only or non-root installs). Pick the archive that matches `uname -sm`:

| `uname -sm` | Archive |
| :--- | :--- |
| `Linux x86_64` | `isola-linux-amd64` |
| `Linux aarch64` | `isola-linux-arm64` |
| `Darwin arm64` | `isola-darwin-arm64` |
| `Darwin x86_64` | `isola-darwin-amd64` |

Use an exact release tag. Do not use the `/releases/latest/download` URL with a fixed filename: the filename includes the version, so an old name returns 404. Replace `VERSION` below with a real tag from the [releases page](https://github.com/dm0xa/isola-browser/releases).

```bash
VERSION=1.0.0                              # a real release tag, without the leading v
GOOS=linux GOARCH=amd64                    # from `uname -sm` above
BASE="https://github.com/dm0xa/isola-browser/releases/download/v${VERSION}"
ARCHIVE="isola-${GOOS}-${GOARCH}-v${VERSION}.tar.gz"

curl -fsSLO "${BASE}/${ARCHIVE}"
curl -fsSLO "${BASE}/checksums.txt"
# Check the archive before running it. checksums.txt lists every archive, so
# check only the one you downloaded. On macOS use `shasum -a 256` instead of sha256sum.
grep "${ARCHIVE}" checksums.txt | sha256sum -c -

tar xzf "${ARCHIVE}"                      # extracts ./isola
./isola                                    # UI + API + relay on :8080
```

The sandbox image is published separately from the binary. Pull the image for the same version and tag it as `isola-browser:electron`, the name the binary launches:

```bash
docker pull ghcr.io/dm0xa/isola-browser:v${VERSION}
docker tag  ghcr.io/dm0xa/isola-browser:v${VERSION} isola-browser:electron
```

The image and the binary must come from the same version because they share the ISOL wire header and the adaptive bitrate ladder. Releases from before per-version images only have `:electron`.

If the package is private, log in first (`docker login ghcr.io`). With a source checkout you can build the image instead (`docker compose build browser-node-electron`). arm64 and x86-64 images are not interchangeable, so build on the target host or a machine with the same architecture. Set `ISOLA_BROWSER_IMAGE` to launch an image with a different name.

Then create the `browser-net` network (command above) and start `./isola`. The rest of this section still applies: the `docker` CLI on `PATH`, socket access and a writable `ISOLA_DATA_DIR`. To run isola as a service, write the unit file yourself; `scripts/install.sh` generates one you can use as a reference.

## Host requirements

Keep an enforcing AppArmor or SELinux policy on the host. Session containers rely on AppArmor's `docker-default` profile or SELinux's container policy as an extra layer of protection, and the entrypoint refuses to start if neither is enforcing.

- `docker info` shows the active profile under `Security Options`.
- Sessions log `MAC confinement active: …` when the check passes.
- `ISOLA_REQUIRE_MAC=0` turns the check off for hosts without either module (not recommended). The installer reports what it finds but never sets this for you. Docker Desktop's Linux VM, for example, has neither.

## Put it behind TLS

isola serves plain HTTP on `8080`. Put a reverse proxy in front of it to handle TLS. Bind the container to loopback so only the proxy can reach it, and set the public origin:

```yaml
# docker-compose.yml (services.isola)
ports:
  - "127.0.0.1:8080:8080"
environment:
  - CORS_ORIGIN=https://isola.example.com
  - TRUSTED_PROXY_CIDRS=172.16.0.0/12
```

`TRUSTED_PROXY_CIDRS` makes per-IP rate limiting use the client address from `X-Forwarded-For` instead of the proxy's address.

The proxy must forward both the API and the WebSocket, including the upgrade headers:

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_read_timeout 3600s;
    proxy_send_timeout 3600s;
}
```

[`nginx/nginx.conf`](../nginx/nginx.conf) has a fuller example, including a commented-out HTTPS and HSTS server block.

## Sizing

Each session container is limited to 2 GB RAM, 3 CPUs and 512 processes. Size the host for the most sessions you expect at once:

- **Cores.** Docker rejects a `--cpus` value higher than the host's core count. The default is 3; on a host with fewer cores, the default drops to the core count. If you set `ISOLA_SESSION_CPUS` higher than the core count, every session fails with Docker exit code `125`.
- **Memory.** About 2 GB per concurrent session, plus memory for the OS, Docker and isola itself.
- **Warm pool.** A warm pool of size *N* keeps *N* idle containers ready, and each one uses a full session's memory while it waits. Once a session takes a container, a new idle one is started, so budget for your peak sessions plus *N*. `warm_pool.tor_size` (default 1) adds idle Tor containers for `tor_enabled` launches on top of that.
- **Disk.** Mostly the browser images, plus `/dev/shm` use.

The Compose stack limits the control plane separately to 1 GB RAM, 2 CPUs and 512 processes, with a read-only root filesystem and no capabilities. These limits cover the Go process, the WebSocket relay and the graph proxy, not the sessions. If you have many viewers at once or large request graphs, raise them with `ISOLA_BACKEND_MEMORY` (for example `2g`) and `ISOLA_BACKEND_CPUS`. The memory limit is also the swap limit, so swap cannot hide a limit that is too low.

## GPU acceleration

If the host has an Intel render device (`/dev/dri/renderD128`), turn on hardware encoding with the GPU overlay:

```bash
docker compose -f deploy/docker-compose.yml -f deploy/docker-compose.gpu.yml up -d
```

The overlay adds `/dev/dri` to the backend and sets `ISOLA_GPU=1`. You need both. The orchestrator checks for `/dev/dri/renderD128` inside its own container before passing the device to a session, so setting only one of them leaves encoding on `libx264` with no error.

The base stack never mounts `/dev/dri`. The device does not exist on macOS or on hosts without a GPU, and mounting it anyway makes `docker compose up` fail. Without a GPU, isola uses software encoding.

Without Compose, pass the same two things yourself: `-v /dev/dri:/dev/dri` and `-e ISOLA_GPU=1`.

## Volumes

| Volume | Purpose |
| :--- | :--- |
| `/var/run/docker.sock` | Required. Lets isola start session containers. |
| `./backend/config.yaml` → `/config.yaml` | Configuration, read-only. Restart to apply changes. |
| `browsers/isola-base/seccomp.json` → `/etc/isola/seccomp.json` | Optional strict seccomp profile, used only when `ISOLA_SECCOMP_PROFILE` points at it. It is off by default because it breaks container setup on Docker 29.x; test it before turning it on. |
| `isola-data` → `/var/lib/isola` | Required for the hardened stack, and for viewers to reconnect after a restart. Holds the session snapshot (`sessions.json`) and per-session policy files. The container's root filesystem is read-only, so without this volume the snapshot is turned off. Set `ISOLA_DATA_DIR` to move it. |

What happens inside a session (cookies, history, files in the browser) is never saved. It exists only in the container and is deleted with it.

## Updating

```bash
git pull
docker compose up --build -d
```

Rebuilding replaces the images. The `isola-data` volume and your `.env` are kept. Running sessions end when their containers are replaced.

## Troubleshooting: sessions fail to start

Start with [`scripts/doctor.sh`](../scripts/doctor.sh). It changes nothing, ends with one `VERDICT` line, and exits with a non-zero code when something is wrong:

```bash
scripts/doctor.sh
```

It checks:

- the Docker runtime (and `colima status`)
- every `isola-*` container
- each container's published `5900/tcp` port, from the host
- the streamer's `/healthz`, from inside the container
- the backend at `${ISOLA_URL:-http://localhost:8080}/api/config` (`ISOLA_PORT` is used when `ISOLA_URL` is not set)

### The usual symptom

The container is healthy but the host cannot reach it. `docker port` shows the port mapping, but `curl http://127.0.0.1:<port>/healthz` is refused. The log shows `published port unreachable, browser-net` (on launch) or `warm pool: claim probe, discarded` (for a warm container). The viewer shows `error_code: sandbox_publish_unreachable`.

Check from inside the container that the streamer is running:

```bash
docker exec <container> bash -c \
  'exec 3<>/dev/tcp/127.0.0.1/5900 && printf "GET /healthz HTTP/1.0\r\n\r\n" >&3 && head -1 <&3'
```

`HTTP/1.0 200 OK` means the streamer works and the problem is port publishing on the host. If the connection is refused, the problem is in the container; check `docker logs <container>`.

### Verdicts

| Verdict | What to do |
| :--- | :--- |
| `ok` | Nothing. |
| `host port publishing is broken (containers healthy)` | Restart the container runtime: `colima restart`, `sudo systemctl restart docker`, or Docker Desktop. Running sessions cannot be fixed; start new ones. |
| `containers are up but the streamer is not answering inside them` | Run `docker logs <container>`. The problem is the image or entrypoint, not the network. |
| `no isola containers running` | Start isola, or check `warm_pool.size`. |
| `backend not reachable` | Start isola, or set `ISOLA_URL` / `ISOLA_PORT` to where it runs. |
| `docker daemon is not reachable` | Start the Docker runtime. |

After restarting the runtime, run `scripts/doctor.sh` again until it prints `VERDICT: ok`. The warm pool refills within about a minute, so the first few launches may start cold.

### A sandbox that exits on its own

`error_code: sandbox_exited` means the container stopped while the backend was waiting for its video stream. The backend log records the exit and the entrypoint's last log line. A session container that dies later, while in use, is logged as `container exited on its own` with its exit code, OOM flag and last 30 log lines; the backend removes the container after recording them.

The usual cause is a Tor connection that did not finish setting up within 45 seconds (60 seconds when an exit country is set). Retrying usually works. Any other reason in the log points to a problem in the sandbox's own startup, not the network.

## Production checklist

- [ ] TLS handled by a proxy in front of isola; container bound to `127.0.0.1`.
- [ ] `CORS_ORIGIN` set to the public origin.
- [ ] `TRUSTED_PROXY_CIDRS` set to your proxy's network.
- [ ] `DISABLE_URL_VALIDATION` is `false` (the default).
- [ ] `ISOLA_API_TOKEN` set (at least 32 characters) so anonymous clients cannot start sessions. Operators store the same value in `localStorage.isola_api_token` for the web UI (see [Configuration](configuration.md#require-a-token-to-create-sessions)).
- [ ] `RATE_LIMITING_ENABLED=true` to limit API abuse per IP.
- [ ] MCP on only if needed, with a strong `ISOLA_MCP_TOKEN` (at least 32 characters). Use different MCP and API tokens unless you have a reason to share one.
- [ ] Host sized for peak sessions, plus the warm pool if enabled.
- [ ] Docker and the host kernel kept up to date. See [Security](security.md).
