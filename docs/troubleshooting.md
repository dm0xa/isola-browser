# Troubleshooting

Start with the logs and the health endpoint:

```bash
docker compose logs -f          # isola process and build services
curl -s localhost:8080/health   # is it running?
```

## Reading the logs

isola writes logs in three places. Which one you need depends on what broke. Each also has a status endpoint, which is often more useful than the log.

### Session container (`isola-streamer`, entrypoint, Electron)

The streamer logs to stderr, which Docker keeps as the container's log. There is no separate log file.

```bash
docker ps -a --filter label=isola.stack=1      # every isola container (sessions and warm pool)
docker ps --filter label=isola.session_id      # running session containers
docker logs -f <container-id>                  # streamer, [browser-node-electron] and Chromium
docker ps -a --filter label=isola.warm=1       # warm-pool containers (no session id)
```

The `isola.stack=1` label is set on everything isola creates: session and warm-pool containers, the Compose services, the `isola` and `browser-net` networks, the `isola-data` volume and the built images. One filter finds the whole deployment. The label is only for operators; isola itself uses `isola.session_id` and `isola.warm` to decide what to keep or remove.

Normal log lines include `isola-streamer listening on :5900`, `cdp: connected to Chromium` and `capture: browser auto-attach enabled`.

The streamer also has status endpoints on port `5900`, which is published on host loopback. Use them when the log is quiet:

```bash
docker exec <container-id> curl -s localhost:5900/debug/encoder   # encoder, input and damage state as JSON
docker exec <container-id> curl -s localhost:5900/healthz         # "ok"
```

### Host process (API, orchestrator, WebSocket relay)

Logs go to stderr. Where to read them depends on how isola was started:

| Started by | Read the logs with |
| :--- | :--- |
| Docker Compose | `docker compose logs -f isola` |
| systemd (installer) | `journalctl -u isola -f` |
| LaunchAgent on macOS (installer) | `tail -f "<install dir>/isola.log"` (default `/opt/isola/isola.log`, or `~/.isola/isola.log` if `/opt/isola` is not writable). Past 50 MB the file is moved to `isola.log.1` and starts over. |
| `scripts/dev-rebuild.sh` | `tail -f /tmp/isola-backend.log` |

Set `LOG_LEVEL` to `debug`, `info` (default), `warn` or `error`. See [Configuration](configuration.md#logging).

### Viewer

Turn on the debug overlay in the viewer and click its **copy** icon, or run this in the browser console:

```js
copy(JSON.stringify(window.__isolaViewerDebug, null, 2))
```

The viewer's **Console** panel shows the console of the page in the sandbox, not isola's own.

## The UI loads but sessions never start

- Check that the container can reach Docker. The stack needs `/var/run/docker.sock` mounted. A missing socket, or one it has no permission to use, is the most common cause.
- Check that `isola-browser:electron` was built: `docker images | grep isola-browser`. If `browser-node-electron` failed, no sessions can start.
- Look for sessions stuck in `provisioning` in the logs. The container may be failing to start; `docker logs <session-container>` shows why.

## Docker errors when a session starts

The orchestrator logs the `docker` error as is. These errors have known causes:

- **`range of CPUs is from 0.01 to N.00, as there are only N CPUs available`**: `ISOLA_SESSION_CPUS` is higher than the host's core count. Docker refuses the request with exit code `125`, so every session fails. Lower it to the core count, or unset it so isola uses `min(3, cores)`. See [Deployment → Sizing](deployment.md#sizing).
- **`failed to set up container networking: network browser-net not found`**: the network does not exist. Compose creates it; for a binary install, create it once with `docker network create browser-net`. See [Deployment → Run without Compose](deployment.md#run-without-compose).
- **`failed to connect to the docker API at unix:///var/run/docker.sock … no such file or directory`**: the `docker` CLI is using the default Linux socket. On macOS nothing listens there, and a LaunchAgent starts isola without a Docker context, so every launch fails. Set the real socket in `isola.env` and reload the LaunchAgent: `DOCKER_HOST=unix://$HOME/.colima/default/docker.sock` for colima (check with `colima status`), or `unix://$HOME/.docker/run/docker.sock` for Docker Desktop. The startup line `orchestrator initialized docker_host=…` shows the value in use.
- **`mkdir /var/lib/isola: permission denied`** (logged as `snapshot: data dir unavailable, persistence disabled`): isola cannot write its snapshot folder. It still runs, but sessions are lost on restart. Set `ISOLA_DATA_DIR` to a folder the user running isola owns. See [Configuration](configuration.md#environment-variables).
- **`could not resolve backend browser-net IP; session service ports stay open to the bridge`**: expected when the backend runs on the host instead of as a container on `browser-net`. There is no backend container whose address could be looked up, so the stream and CDP ports cannot be limited to it. Turn off container-to-container traffic on the bridge instead (see [Run without Compose](deployment.md#run-without-compose)).

### A session container exits right away

If a session never reaches `running`, it ends with one of these errors (see [API](api.md#create-a-session)):

- `error_code: sandbox_exited`: the container stopped during startup. The backend log records the exit.
- `mode_unsupported`: a restricted session was refused because the browser image does not enforce its limits. Update the image to the version of isola you run.
- `stream_not_ready`: the container stayed up but its streamer never answered.

The backend removes the container once it has recorded the exit, so `docker logs` finds nothing afterwards; search the backend log for `container exited on its own` instead. To watch a startup failure live, run the image by hand:

```bash
# Run the image with the same entrypoint and read why it exited
docker run --rm --cap-add NET_ADMIN --network browser-net \
  -e RESOLUTION=1280x720 isola-browser:electron
```

The entrypoint exits with code `2` and prints a `FATAL:` line with the cause:

- `FATAL: cannot determine default gateway for session service ports`: the image has no `ip` command (`iproute2` is missing), so it cannot read the default route. Current images include it; rebuild an older local image.
- `FATAL: no enforcing MAC policy confines this container`: the host has no AppArmor or SELinux profile. See [Deployment → Host requirements](deployment.md#host-requirements). Hosts without either (Docker Desktop's Linux VM, for example) always hit this. Turn one on, or set `ISOLA_REQUIRE_MAC=0`: in `isola.env` for a service install, exported in the shell for a binary you run by hand, or in front of `docker compose up`.

These container log lines are normal and not errors: `Fontconfig error: No writable cache directories` and `Failed to create /home/isolauser/.cache for shader cache`. They come from the read-only root filesystem and the tmpfs home folder.

## The stream is blank or frozen

- isola detects and recovers from the two most common causes of a frozen picture on its own: a blocked renderer and empty captures. The **recover** button in the toolbar handles a stalled page. For how the stream works, see [Transport](transport.md).
- A page that uses all the CPU (heavy WebGL, a runaway script) can hit the container's 3 CPU limit. That is the limit working, not a bug.
- If the picture is frozen but frames are still arriving, the page itself stopped changing.

## A site says the browser is not supported

The sandbox runs a current Chromium. Electron's default user agent names Electron (`electron-runner/1.0.0 … Electron/45.1.0`), and user-agent checks used on many betting and banking sites (based on bowser or UAParser) saw "Electron" and refused to load. Current images use a plain Chrome user agent (`Chrome/<Chromium version>` with no Electron or app name), so `bowser.parse` reports `Chrome`.

The page's client hints match that user agent. When a tab is created, the streamer calls `Emulation.setUserAgentOverride` before the page's first script runs, so these all describe the same client:

- `navigator.platform`: `Linux x86_64` on every architecture
- `navigator.languages`: `en-US,en` by default. A locale you set expands to the tag, its base language and English, for example `sv-SE,sv,en-US,en`.
- `navigator.userAgentData.brands`: `Chromium` and `Google Chrome`
- the `Sec-CH-UA` and `Accept-Language` headers

If a site still refuses, the user agent and client hints are not the cause. Things that are not adjusted:

- the timezone is `UTC` unless `session.timezone` (or a `timezone` at launch) sets one
- WebGL is SwiftShader (software rendering)
- the window has no browser toolbar
- there are no speech voices

Check geolocation, account state or a bot check based on one of those, and note which one you checked.

## Sessions end sooner than expected

- `session.default_min` (default 10) sets the starting length and `session.max_min` (default 30) the maximum.
- `session.inactivity_min` (default 5) ends an idle session.
- With `session.timer=false`, the sandbox closes as soon as the owner leaves. There is no countdown or extend button. This is expected.

## High resolutions fail or the container is killed

Resolutions above `session.max_resolution` are scaled down before the container starts. Captures much larger than the default can use up the 2 GB memory limit. Lower `max_resolution`, or raise the container memory limit only if the host has room (see [Sizing](deployment.md#sizing)).

## Names do not resolve inside a session

- In `plain` mode, `dns.servers` entries must be IP addresses. Hostnames are rejected at startup.
- In `tls` or `https` mode, at least one entry is required. IP-based servers need a certificate that includes the IP (Cloudflare and Google have one); otherwise use a hostname.
- If the backend cannot find the browser network's address, it falls back to plain DNS and logs a warning. Check the logs for it.

## Behind a reverse proxy

- **The WebSocket does not connect:** the proxy must pass the `Upgrade` and `Connection` headers and use long timeouts. See [Deployment](deployment.md#put-it-behind-tls).
- **CORS errors in the browser console:** set `CORS_ORIGIN` to your public origin.
- **Rate limiting blocks real users:** set `TRUSTED_PROXY_CIDRS` so isola sees client IPs instead of the proxy's.

## GPU encoding is not used

The host needs `/dev/dri/renderD128`, and isola needs both `ISOLA_GPU=1` and the `/dev/dri` mount, because the backend checks for the device inside its own container. With Compose, the GPU overlay sets both: `-f deploy/docker-compose.gpu.yml`. Without them isola uses software encoding, which is expected.

## `POST /api/sessions` returns 401

`ISOLA_API_TOKEN` (or `api.token`) is set, and the request has no `Authorization: Bearer <token>` header or the token is wrong.

- **Web UI:** check that `GET /api/config` shows `create_auth_required: true`, then run `localStorage.setItem('isola_api_token', '<token>')` on the isola page, using the same value as in the container's environment.
- **curl or scripts:** add `-H "Authorization: Bearer $ISOLA_API_TOKEN"`.

## MCP returns 401 or `/mcp` is missing

- **`401`:** the `Authorization: Bearer <token>` header is missing or wrong. It must match `mcp.token` / `ISOLA_MCP_TOKEN` in the running `isola` container.
- **The backend does not start:** `ISOLA_MCP_ENABLED=true` but `ISOLA_MCP_TOKEN` is missing or shorter than 32 characters. Generate one with `openssl rand -hex 32`.
- **`/mcp` is not available:** in a rare older setup, `mcp.enabled` is true but the token is empty at runtime. isola logs an error and skips `/mcp`. Set a valid token and restart. Check with `docker logs isola 2>&1 | grep MCP`, which should say `/mcp` is mounted.
- **Cursor shows no tools:** reload MCP after deploying. On macOS, export `ISOLA_MCP_TOKEN` before starting Cursor, because the Dock app does not read `.env`.
- **`navigate` or `create_session` fails right after start:** the control socket is usually not ready yet. The server retries `503` responses automatically. If it still fails, read the session container's logs. (`docker compose logs browser-node-electron` is the image build service; find running session containers by their `isola.session_id` label, see [Reading the logs](#reading-the-logs).)
- **`snapshot` is empty and `click` fails:** call `snapshot` again once `document_seen` is true, or call `inspect_session` first.

## A share link cannot click or type

Share links are view-only. Use the session token to control the session.

## Resetting everything

```bash
docker compose down          # stop
docker compose down -v       # stop and remove the isola-data volume
just clean                   # also removes unused Docker resources
```
