# Configuration

isola reads settings from a YAML file and from environment variables. Environment variables override the file, and the file overrides the built-in defaults.

- **Compose:** the stack mounts [`backend/config.yaml`](../backend/config.yaml) into the container at `/config.yaml`. Edit it and restart the stack to apply changes.
- **Environment variables:** every setting can also be set as an environment variable, with or without an `ISOLA_` prefix. isola checks `ISOLA_<NAME>` first, then `<NAME>`. For example, both `DNS_MODE` and `ISOLA_DNS_MODE` work.
- **`.env`:** [`docker-compose.yml`](../docker-compose.yml) passes values from `.env` to the container. Copy [`.env.example`](../.env.example) to `.env` to change the defaults.

## `config.yaml` reference

### `server` / `docker`

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `server.port` | `"8080"` | `PORT` | HTTP port isola listens on inside the container. |
| `docker.host` | `unix:///var/run/docker.sock` | `DOCKER_HOST` | Docker endpoint used to start session containers. |

### `dns`

How session containers resolve names. See [Encrypted DNS](#encrypted-dns) for DoT and DoH.

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `dns.mode` | `plain` | `DNS_MODE` | `plain`, `tls` (DNS over TLS) or `https` (DNS over HTTPS). |
| `dns.servers` | `1.1.1.1`, `8.8.8.8`, `9.9.9.9` | `DNS_SERVERS` (comma-separated) | DNS servers. In `plain` mode they must be IP addresses. |

### `tor`

Optional exit-country setting for sessions started with `tor_enabled` (see the [API](api.md#create-a-session) and [Automation](automation.md#tools)). A session's own `tor_country` overrides it.

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `tor.exit_country` | *(empty)* | `TOR_EXIT_COUNTRY` (comma-separated) | Two-letter country code(s) (ISO 3166-1) for Tor exits, for example `se` or `se,no`. Empty means any exit. |

The setting is strict (`StrictNodes`). If no exit in the chosen country is reachable, the session fails to start instead of using another country. A country with few exits can also make Tor slower to connect. Limiting exits makes Tor less anonymous, so treat this as a routing setting, not a privacy feature.

The sandbox will not browse without Tor. It waits 45 seconds for a Tor connection (60 seconds with an exit country set) and exits if there is none. The backend waits longer for the streamer (75 seconds, or 90 with an exit country), so a session that runs out of time ends with `error_code: sandbox_exited` instead of a streamer timeout, and the backend log records the exit.

### `cors`

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `cors.origin` | `http://localhost:8080` | `CORS_ORIGIN` | Allowed browser origin(s). Set this to your public origin when isola runs behind a reverse proxy on another host. Separate several origins with commas or spaces. The first one is also used to build share links when the request's `Origin` is not in the list. |

### `session`

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `session.default_min` | `10` | `SESSION_DEFAULT_MIN` | Starting session length in minutes (`0` = no limit). |
| `session.max_min` | `30` | `SESSION_MAX_MIN` | Longest a session can be extended to. |
| `session.extend_min` | `5` | `SESSION_EXTEND_MIN` | Minutes added by each extend. |
| `session.inactivity_min` | `5` | `INACTIVITY_MIN` | Idle minutes before a session ends. An open viewer counts as activity even if the page is not changing, and so does any API call by the owner (polling `/network`, `/intel` or the session itself) and any MCP tool call on it. This closes sandboxes nobody is watching, not ones that are just quiet. |
| `session.timer` | `true` | `SESSION_TIMER` | When `false`, there is no countdown and no extend; the sandbox closes when the owner leaves. |
| `session.resolution` | `"1920x1080"` | `RESOLUTION` | Default capture resolution. |
| `session.max_resolution` | `"1920x1080"` | `MAX_RESOLUTION` | Maximum resolution. Larger requests are scaled down, keeping the aspect ratio, before the container starts. |
| `session.network_log_max_entries` | `1000` | `NETWORK_LOG_MAX_ENTRIES`, `ISOLA_NETWORK_LOG_MAX_ENTRIES` | How many requests a session's network log keeps. Older requests are dropped. The viewer, the Analysis panel, REST `GET /api/sessions/{id}/network` and MCP `get_network` all show the same entries. Only metadata is kept. Values of `0` or less use the default; values above `10000` are capped at `10000`. |
| `session.timezone` | *(empty)* | `SESSION_TIMEZONE`, `ISOLA_SESSION_TIMEZONE` | IANA timezone the page sees (for example `Europe/Stockholm`) when a session does not set its own. Checked at startup. Empty means UTC. |
| `session.locale` | *(empty)* | `SESSION_LOCALE`, `ISOLA_SESSION_LOCALE` | BCP-47 locale the page sees (for example `sv-SE`) when a session does not set its own. Sets `navigator.languages`, `Intl` formatting and `Accept-Language`. Checked at startup. The tag is expanded the way Chrome does it: `sv-SE` becomes `sv-SE,sv;q=0.9,en-US;q=0.8,en;q=0.7` (four `navigator.languages` entries) and `en-GB` becomes `en-GB,en;q=0.9`. Empty means `en-US`. |
| `session.ca_file` | `""` | `SESSION_CA_FILE`, `ISOLA_SESSION_CA_FILE` | PEM file with extra root certificates the sandbox browser trusts. Needed on networks that inspect TLS: [restricted sessions](api.md#restricted-mode) cannot open pages there without it. Only add a root you control, because the browser accepts any certificate it signs. Separate from `intel.ca_file`, which covers recon only. With Docker Compose, put the file in `./certs/`. isola fails to start if it cannot read the file. |

By default the launcher in the UI picks a random locale and timezone pair that fit together (from `frontend/src/lib/identityProfiles.ts`) and sends both, which overrides the settings above. If you choose one of them on the start page, that half of the pair is fixed; if you choose both, exactly that pair is sent. Warm containers get the chosen values applied over CDP, so the random choice does not force a cold start.

The Compose `.env` sets `RESOLUTION=1280x720`, which overrides the file default of `1920x1080`.

### `intel`

On-demand recon for a host seen in a session: passive DNS lookups and active probes. Nothing runs until someone names a host, and each check is a single limited request from inside the sandbox.

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `intel.enabled` | `true` | `INTEL_ENABLED`, `ISOLA_INTEL_ENABLED` | Turns on `GET /api/sessions/{id}/intel` and the `host_intel` / `probe_host` MCP tools. When `false`, the endpoint returns `403` and the Recon tab is disabled. Recon is the only feature that sends requests on a user's behalf, and probes show up in the target's logs, so turn it off when sessions must only load pages. |
| `intel.ca_file` | `""` | `INTEL_CA_FILE`, `ISOLA_INTEL_CA_FILE` | PEM file with extra root certificates for recon. Needed on networks that intercept TLS (such as a corporate proxy); otherwise every probe fails with `x509: certificate signed by unknown authority`. Certificate checks are never turned off. isola fails to start if it cannot read the file. |

The passive checks (IPs, PTR, CNAME, ASN, organisation, country) use DNS only. The active checks (`robots`, `securitytxt`, `sitemap`, `wellknown`, `favicon`) request the target host itself. Nothing else is contacted, so only your DNS resolver (which also carries the ASN TXT query) and the host you named see the lookup. In a Tor session, recon goes through Tor: HTTP through the SOCKS proxy and DNS through Tor's DNS port. Tor's DNS port answers A, AAAA and PTR queries but not TXT, so ASN data is reported as unavailable. See [Third parties](third-parties.md).

### `warm_pool`

Pre-started containers, so a session is ready as soon as the user presses enter instead of waiting for a container to start. Each warm container uses a full session's memory (the container limit, 2 GB by default, see `ISOLA_SESSION_MEMORY_MB`), so size the pool for the number of sessions you expect at once.

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `warm_pool.enabled` | `false` | `WARM_POOL_ENABLED` | Keep pre-started containers ready. |
| `warm_pool.size` | `1` | `WARM_POOL_SIZE` | Number of idle containers to keep ready (at least 1). |
| `warm_pool.tor_size` | `1` | `WARM_POOL_TOR_SIZE` | Number of idle Tor containers to keep ready (`0` = Tor sessions start cold). |

`size` only counts idle containers. When a session takes a container, it leaves the pool and a replacement starts in the background. Until the replacement is ready, the pool is empty, so a second launch in that time starts cold. Set `size: 2` to keep one ready while another is in use. Idle containers that stopped or stopped responding are replaced on the next check.

Empty slots are filled one at a time with a pause between each, so a large pool fills gradually instead of starting every container at once. If filling a slot fails, isola tries again on the next check instead of retrying straight away.

A warm container is only used when the request matches how it was started:

- the isola transport
- the configured frame rate
- exactly the configured resolution (`session.resolution`)

Idle windows are never resized, because Chromium applies a resize slowly and the first frame would take longer than a cold start. The web UI launches at the resolution chosen in the launcher, so the preset that equals `session.resolution` (both default to `1920x1080`) gets a warm container. The viewer then adjusts the capture to the window's shape with `POST /api/sessions/{id}/resize`, the same call used when you resize the window.

Sessions in [restricted mode](api.md#restricted-mode) never use a warm container. Theme, timezone and locale do not need to match. They are applied over CDP after the container is taken (through the streamer's `/identity`, before the first page load), so a light-theme request can use a container started in dark mode.

These requests start cold: another resolution ("My screen", or a size set by an API caller), another frame rate, a Tor exit country different from `tor.exit_country`, or a bandwidth limit. The session timer starts when the session opens either way.

Tor sessions have their own warm containers. The entrypoint starts Tor as a separate user and blocks the browser's direct internet access, and neither can be turned on after the container has started. A warm Tor container is only used by a Tor request whose exit country equals `tor.exit_country`. `tor_size` is counted on top of `size`. `0` turns Tor warm containers off. If filling a Tor slot fails (for example on a network that blocks Tor), isola waits five minutes before trying again.

### `browser`

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `browser.theme` | `auto` | `BROWSER_THEME` | `dark`, `light` or `auto`. |
| `browser.image` | `isola-browser:electron` | `BROWSER_IMAGE`, `ISOLA_BROWSER_IMAGE` | Docker image for session containers. Defaults to the image the Compose stack builds. Point it at a published image to skip building locally. |

`browser.type` and `browser.chromium` exist so Chromium flags can be passed to the Electron image. isola has one browser image (`isola-browser:electron`) and one transport.

### `settings`

What the landing page shows.

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `settings.resolution_visible` | `true` | | Show the resolution picker. |
| `settings.resolutions` | `1080p`, `720p` | | Resolutions in the picker. |
| `settings.browser_visible` | `false` | | Show the browser picker (hidden, because there is one Electron image). |
| `settings.transport_visible` | `false` | | Show the transport picker (there is one transport). |
| `settings.transports` | `isola` | | Available transports. |
| `settings.default_transport` | `isola` | `DEFAULT_TRANSPORT` | Transport used when none is requested. |
| `settings.isola_tabs` | `true` | | Show the tab bar and address bar in the viewer. |

### `api`

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `api.token` | none | `API_TOKEN`, `ISOLA_API_TOKEN` | One or more bearer tokens for `POST /api/sessions`. In YAML: a string, a comma-separated string or a list. In env: comma-separated. Each token must be at least 32 characters. Empty means anyone can create sessions. |

When any token is set, `GET /api/config` includes `create_auth_required: true`, and the UI sends the token from `localStorage.isola_api_token` (or a signed-in `access_token`). Any configured token is accepted. MCP `create_session` calls the handler directly and does not need this token.

### `mcp`

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `mcp.enabled` | `false` | `MCP_ENABLED`, `ISOLA_MCP_ENABLED` | Serve the MCP endpoint at `POST /mcp`. |
| `mcp.token` | none | `MCP_TOKEN`, `ISOLA_MCP_TOKEN` | One or more bearer tokens, required on every MCP request. Same formats as `api.token`. Each must be at least 32 characters when MCP is on. |
| `mcp.secrets` | none | `MCP_SECRETS`, `ISOLA_MCP_SECRETS` | Passwords MCP agents may use by name. A list of `name` (letters, digits, `-`, `_`), `value` (at least 8 characters) and `sites` (host names; subdomains are included). The variable holds the same list as a JSON array and replaces the one in the file. isola does not start if an entry is invalid. See [Named secrets](automation.md#named-secrets). |

If `mcp.enabled` is true and no token is set, or a token is shorter than 32 characters, isola fails to start. Generate tokens with `openssl rand -hex 32`. See [Automation → MCP](automation.md#mcp-model-context-protocol).

### `capture`

Optional recording behind the viewer's **Record** button. While recording, the streamer keeps every response body it already reads to compute a hash (documents, scripts, stylesheets, fonts, images, XHR/fetch), and the control plane copies them to the host.

Not recorded: media responses, WebSocket/SSE frames, POST bodies and worker/OOPIF traffic.

Archives are stored under `<dir>/<session_id>/` as a folder tree that mirrors the URLs (`files/<host>/<path>…`), with `index.txt` (URL → file) and `meta.json`. Within one recording, identical bodies are stored once (matched by SHA-256) and hard-linked. Archives are kept after the session ends. Examples:

```
captures/<session_id>/files/example.com/index.html
captures/<session_id>/files/www.wikipedia.org/w/load.php
captures/<session_id>/files/api.example.org/v2/items.json__q_page_2
captures/<session_id>/files/www.wikipedia.org/w/load~3f2a1c9b7d.css   # changed content
```

The same URL with the same hash is written once. When the content at a URL changes, the new version gets a `~<sha256[:12]>` suffix. The same bytes served from several URLs are stored as one file with several hard links.

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `capture.enabled` | `false` | `ISOLA_CAPTURE_ENABLED` | Show the Record button and turn on the capture API. Off by default because recordings write real files to the host disk. `GET /api/config` reports `capture_enabled`. |
| `capture.dir` | `<ISOLA_DATA_DIR>/captures` | `ISOLA_CAPTURE_DIR` | Folder where archives are stored. |
| `capture.max_file_bytes` | `8388608` | `ISOLA_CAPTURE_MAX_FILE_BYTES` | Largest single body, after decompression. Larger files are listed as `too_large` and not stored. While recording, this also raises how much of a body the streamer reads. |
| `capture.max_record_bytes` | `268435456` | `ISOLA_CAPTURE_MAX_RECORD_BYTES` | Limit per recording. When reached, the recording stops adding files and is marked `truncated`; the session keeps running. |
| `capture.total_quota_bytes` | `2147483648` | `ISOLA_CAPTURE_TOTAL_QUOTA_BYTES` | Limit for all archives together, checked at startup and every hour. The oldest finished archives are deleted first. |
| `capture.retention_days` | `30` | `ISOLA_CAPTURE_RETENTION_DAYS` | Delete archives whose recording ended more than this many days ago. `0` turns age-based deletion off. |

The streamer writes to the container's `/home/isolauser` tmpfs (512 MB). The control plane copies files and manifests while the session runs, and once more before the container stops. If the container dies between copies, the archive is marked incomplete (`tombstone`), with a manifest entry for each request whose file was never copied. Recording only observes: it adds no delay beyond the SHA-1 body read that already happens and makes no extra CDP calls.

### `logging`

| Key | Default | Env | Meaning |
| :--- | :--- | :--- | :--- |
| `logging.level` | `info` | `LOG_LEVEL` | `debug`, `info`, `warn` or `error`. |

## Environment variables

These are in addition to the variables listed above:

| Variable | Scope | Meaning |
| :--- | :--- | :--- |
| `ISOLA_PORT` | Compose / `.env` | Host port for the UI and API (default `8080`). Read by Compose, not by isola. |
| `DISABLE_URL_VALIDATION` | Container | When `true`, skips URL safety checks when a session is created. Do not turn this on in a shared or public deployment. |
| `ISOLA_SESSION_MEMORY_MB` | Container | RAM limit per session container in MB (default `2048`). |
| `ISOLA_SESSION_CPUS` | Container | CPU limit per session container (default `3`; fractions such as `1.5` are allowed). |
| `ISOLA_SESSION_PIDS` | Container | Process limit per session container (default `512`). |
| `ISOLA_DATA_DIR` | Container | Folder for the session snapshot (`sessions.json`) and per-session policy files. Default `/var/lib/isola`. If the user running isola cannot write to it, saving is skipped and the log shows `data dir unavailable, persistence disabled`. |
| `ISOLA_BROWSER_IMAGE` | Container | Docker image for session containers (default `isola-browser:electron`, which the Compose stack builds). Point it at a published image to skip building locally. |
| `ISOLA_MAX_SESSIONS` | Container | Maximum active sessions (starting or running) on the whole instance. Unset or `0` means no limit. Launches over the limit get HTTP `429` (`max_sessions_reached`). |
| `ISOLA_GPU` | Container | Set to `1` to pass `/dev/dri` into session containers for hardware encoding. Only works if the backend can see `/dev/dri/renderD128` itself. With Compose, use the GPU overlay (`-f deploy/docker-compose.gpu.yml`). |
| `ISOLA_SECCOMP_PROFILE` | Container | Path to a seccomp profile for session containers. |
| `ISOLA_REQUIRE_MAC` | Container | Require AppArmor or SELinux to be enforcing for session containers; without one, the entrypoint refuses to start. Default `1`. Set `0` to allow a host without either (not recommended). The installer reports what it finds but never sets this. |
| `RATE_LIMITING_ENABLED` | Container | When `true`, allows 120 mutating REST calls per minute per client IP (GET and HEAD are not counted). Recommended for hosts on the internet. |
| `DATABASE_URL`, `REDIS_URL`, `JWT_SECRET`, `AUTH_ENABLED` | Container | Multi-user store and JWT login. Not needed for the default Compose stack. `AUTH_ENABLED=true` requires a `JWT_SECRET` of at least 32 characters. |

## Common recipes

### Change the public port

```bash
# .env
ISOLA_PORT=9000
```

### Longer sessions

```bash
# .env
SESSION_DEFAULT_MIN=30
SESSION_MAX_MIN=120
INACTIVITY_MIN=15
```

### Bigger or smaller session containers

Change the per-session limits (defaults: 2 GB RAM, 3 CPUs, 512 processes). This only raises the limit, so a session can use more before it is killed for running out of memory. The host still needs that much free (see [Getting started → Requirements](getting-started.md#requirements)). Values must be positive; other values are ignored and the default is used.

Docker rejects a `--cpus` value higher than the host's core count. On a host with fewer than 3 cores, leave `ISOLA_SESSION_CPUS` unset and isola uses the core count. A higher value makes every session fail with Docker exit code `125`.

```bash
# .env
ISOLA_SESSION_MEMORY_MB=4096   # 2g -> 4g
ISOLA_SESSION_CPUS=4
ISOLA_SESSION_PIDS=1024
```

This applies to new sessions. Rebuild the backend image for it to take effect:

```bash
docker compose up -d --build isola
```

### Cap concurrent sessions

isola runs several sessions at once by default. Each launch adds a session and none of the caller's other sessions are closed, so anyone who can call `POST /api/sessions` can keep starting sessions until the host runs out of memory. Set `ISOLA_MAX_SESSIONS` to the number of sessions the host can handle (see the sizing table in [Getting started → Requirements](getting-started.md#requirements)). Launches over the limit get HTTP `429` with the code `max_sessions_reached`, and the UI shows *Maximum concurrent sessions reached*.

```bash
# .env: allow up to 5 sessions at once
ISOLA_MAX_SESSIONS=5
```

Running sessions are not affected; the limit only applies to new launches. On hosts reachable from the internet, also set `ISOLA_API_TOKEN` and `RATE_LIMITING_ENABLED`.

When the UI gets a `429`, it shows *waiting for a free session* and retries a few times with increasing delays, following the backend's `Retry-After` header, before showing an error. `GET /api/config` also reports the limit as `max_sessions` (`0` = no limit).

### Encrypted DNS

Set `dns.mode` to `tls` or `https`. Each `servers` entry is then a DoT or DoH server. A bare IP or hostname is expanded to a full address, and a full `tls://` or `https://` URL is used as is.

```yaml
dns:
  mode: "https"
  servers:
    - "1.1.1.1"                       # -> https://1.1.1.1/dns-query
    - "https://dns.google/dns-query"  # used as is
    - "tls://dns.quad9.net:853"       # the scheme overrides the mode
```

In `tls` and `https` mode, the backend runs a small DNS forwarder on the browser network and points containers at it. The forwarder sends queries upstream encrypted. The container firewall only allows port 53 to the backend. If the backend cannot find its browser-network address, it falls back to plain DNS and logs a warning.

### Turn on the warm pool

```yaml
warm_pool:
  enabled: true
  size: 2
  tor_size: 1   # one idle Tor container for tor_enabled launches
```

Or with environment variables: `WARM_POOL_ENABLED=true WARM_POOL_SIZE=2 WARM_POOL_TOR_SIZE=1`.

With `size: 2`, one container is used by a session and the other stays idle, so two launches in a row both start warm. `tor_size` is counted separately: the example above keeps 2 normal and 1 Tor container idle. With `tor_size: 0`, Tor launches start cold, including the wait for a Tor connection.

### Require a token to create sessions

In `.env` (used by Compose):

```bash
ISOLA_API_TOKEN="<openssl rand -hex 32>"
# several: ISOLA_API_TOKEN="token-one,token-two"
```

Or in `config.yaml`:

```yaml
api:
  token:
    - "<openssl rand -hex 32>"
    - "<another>"
```

API clients send `Authorization: Bearer <token>` with `POST /api/sessions`. For the web UI, set the same value once in the browser console on the isola page:

```js
localStorage.setItem('isola_api_token', '<your token>')
```

See [Security → API and MCP authentication](security.md#api-and-mcp-authentication).

### Turn on MCP

In `.env` (used by Compose):

```bash
ISOLA_MCP_ENABLED=true
ISOLA_MCP_TOKEN="<openssl rand -hex 32>"
# several: ISOLA_MCP_TOKEN="token-one,token-two"
```

Or in `config.yaml`:

```yaml
mcp:
  enabled: true
  token:
    - "<openssl rand -hex 32>"
    - "<another>"
```

Point any MCP client at `POST /mcp` with `Authorization: Bearer <token>` (see [Automation → MCP](automation.md#mcp-model-context-protocol)).
