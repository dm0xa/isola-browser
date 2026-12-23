# Getting started

This guide gets you from a clean host to a first live session. Most of the time goes into the first image build.

## Requirements

isola has two parts:

- the **control plane**: the `isola` process, which serves the UI, the API and the WebSocket relay
- the **browser sandbox**: one Docker container per session

### Control plane

The `isola` binary runs without Docker or a browser, but it cannot launch sessions without the sandbox image. The process uses about 16 MB of RSS when idle. The table below is the headroom to leave on the host.

| | Minimum | Recommended |
| :--- | :--- | :--- |
| CPU | 1 vCPU | 2 vCPU |
| RAM | 128 MB | 256 MB |
| Disk | ~50 MB | ~100 MB |
| OS | Linux (x86-64/arm64) or macOS | |
| Network | one TCP port (default `8080`) | |

### Browser sandbox

Each session container has hard limits:

| Limit | Default | Setting |
| :--- | :--- | :--- |
| Memory | 2 GB (`--memory 2g --memory-swap 2g`) | `ISOLA_SESSION_MEMORY_MB` |
| CPU | 3 (`--cpus 3`) | `ISOLA_SESSION_CPUS` |
| Processes | 512 | `ISOLA_SESSION_PIDS` |

See [Configuration](configuration.md#environment-variables).

- An idle session (empty page) uses about 320 MB. Plan for 1–2 GB per active session, depending on the page.
- The `isola-browser:electron` image takes about 1.2 GB of disk.
- Docker rejects a `--cpus` value higher than the host's core count. On a host with fewer than 3 cores, the default drops to the core count. If you set `ISOLA_SESSION_CPUS` yourself, keep it at or below the core count.
- Each pre-started ("warm") container costs one session's RAM while it waits.

`ISOLA_BROWSER_IMAGE` (or `browser.image` in `config.yaml`) sets which image is launched. [`scripts/install.sh`](../scripts/install.sh) uses it to point at the published `ghcr.io/dm0xa/isola-browser:electron` image, and builds locally only if that fails.

isola runs several sessions at once. Starting a session never closes another one. On a shared or public host, set `ISOLA_MAX_SESSIONS` to what the host can handle; launches over the limit get HTTP `429` (`max_sessions_reached`). See [Configuration → Cap concurrent sessions](configuration.md#cap-concurrent-sessions).

### Full stack

- Docker 24+ with BuildKit and Compose v2.
- The `docker` CLI on `PATH`. isola runs the CLI, so the daemon alone is not enough.
- Access to `/var/run/docker.sock`, which isola uses to start and stop session containers.
- A Docker network named `browser-net`. Compose creates it. For a binary install, create it yourself: `docker network create browser-net`.
- Disk: the `isola` image is about 82 MB and `isola-browser:electron` about 1.2 GB. With Docker's build cache, plan for at least 5 GB, or about 20 GB for a small deployment.

For a small deployment (2–3 concurrent sessions) use 4+ vCPU, 8+ GB RAM and 20+ GB disk.

### All-in-one server

When the control plane, Docker and the sandboxes run on one host, plan for about 2 GB of RAM for the OS, Docker and the control plane, plus about 2 GB of RAM and 1–2 vCPU per session.

| Concurrent sessions | vCPU | RAM |
| :--- | :--- | :--- |
| 2–3 | 4 | 8 GB |
| ~5 | 8 | 16 GB |
| ~10 | 16 | 32 GB |

The 2 GB per session is the container limit, so it is the worst case. Light pages use less. Add CPU and RAM for each warm container as well.

## Run it

```bash
git clone https://github.com/dm0xa/isola-browser.git
cd isola-browser
docker compose up --build
```

Open <http://localhost:8080>. One process serves the UI, the API and the WebSocket relay. You do not need a `.env` file; the defaults work.

The first `up --build` compiles the Go backend, builds the React frontend, and builds the `isola-browser:electron` and `isola` images. Later starts reuse the cached layers.

Other ways to install:

- [`scripts/install.sh`](../scripts/install.sh) installs the `isola` binary and a systemd service (or a macOS LaunchAgent). It also installs Docker and creates the `browser-net` network if needed. See [Deployment → Run without Compose](deployment.md#run-without-compose).
- [Deployment → Manual install](deployment.md#manual-install) downloads the release archive, checks its checksum, pulls the sandbox image and creates the network by hand.

To run in the background and follow the logs:

```bash
docker compose up --build -d
docker compose logs -f
```

**macOS:** the sandbox will not start without an enforcing AppArmor or SELinux policy, and Docker Desktop's Linux VM has neither. Start the stack with `ISOLA_REQUIRE_MAC=0 docker compose up --build`. For a binary install, set `ISOLA_REQUIRE_MAC=0` in `isola.env`; the installer warns you when no policy is present. On Linux, leave it at the default `1`.

## Your first session

1. On the landing page, enter a URL and start a session. isola creates a container, starts the browser and connects the stream.
2. The line under the address has the settings for the next session: picture size, the language and time zone pages see, and **Tor**. Click the size or the language to see the choices; click **Tor off** to switch it on. When Tor is on, a purple `Tor` chip shows in the footer next to the backend status dot, and a purple glow shows behind the logo. The settings are remembered for the next launch.
3. The viewer shows the live page under two rows. The top row has the tabs, the time left with **+5 min**, sound, the **⋮** menu and **✕**, which ends the session after a second click. When the tabs do not fit, a button with their number lists them all. The row below has back, forward, reload and the address. With [MCP](automation.md) on, **Invite an agent** in the **⋮** menu lets an AI agent [join the session](automation.md#inviting-an-agent-into-your-session). A session started through Tor has a `Tor · <country>` badge next to the address, showing the exit relay the circuit actually uses (hover for the IP).

   Right-click the page for **Copy**, **Paste**, **Select all** and, on a link, **Open link in new tab**. The two icons below them save a PNG: what is visible now, or the whole page from top to bottom (up to 20,000 pixels). A whole-page picture scrolls the page for a moment and puts it back.
4. Sessions have a time limit (see [`session` in Configuration](configuration.md#session)). The default is 10 minutes. You can extend it in 5-minute steps up to 30 minutes.
5. Closing a session deletes its container. Nothing is kept unless you recorded its downloads (below).

### Optional: record a session's downloads

Set `ISOLA_CAPTURE_ENABLED=true`, restart isola, and choose **Record files** from the viewer's menu. isola saves every response body the sandbox downloads, with its URL, status, MIME type, size, hash and timestamps. Identical bodies are stored once.

- While recording, a chip shows `REC mm:ss · X MB`. Stop recording from the same menu, or let it stop when the session ends.
- **Saved files** opens the Resources panel next to the live view, at the bottom or the side. Drag its edge to resize it, or unpin it to lay it over the page, where it is slightly see-through until you point at it. The new tab icon opens the same archive at `/session/<id>/captures`.
- Files are grouped by host, or by MIME type in **type** mode. Groups can be collapsed and searched. Each row shows the path under its host, the URL, MIME type, size and save time, plus a version badge when the content at a URL changed.
- You can download single files or the whole archive as a zip, and preview text and images. HTML is shown as source and never run.
- Archives are stored under `<ISOLA_DATA_DIR>/captures/<session_id>/` as a folder tree that mirrors the URLs (`files/<host>/<path>…`, with `index.txt` mapping URLs to files). They are kept after the session ends.
- The archive key is shown once and stored in the browser's `localStorage`. Without it, an operator with the create token can still download the archive.
- Media responses, WebSocket/SSE frames, POST bodies and worker requests are not recorded. See [Configuration](configuration.md#capture).

### Optional: launch from the address bar

The landing page reads a `q` parameter, so you can add isola as a search engine ("site search" in Chrome, a keyword bookmark in Firefox):

```
https://isola.example/?q=%s
```

The text is filled into the address box. **Open →** treats it like typed input: a URL opens that site, and anything else becomes a DuckDuckGo search. Add `autorun=1` to start the session without pressing **Open**:

```
https://isola.example/?q=%s&autorun=1
```

With `autorun`, every visit starts a container, so only use it for links you mean to open. Both parameters are removed from the address bar after they are read, so reloading the page does not start another session.

### Optional: install it as an app

Chrome and other Chromium browsers can install the landing page as a desktop app that opens in its own window.

1. Open isola over `http://localhost` or HTTPS. Installing needs a secure context, and a plain-HTTP hostname is not one.
2. Click the install icon in the address bar, or the **Install app** button in the bottom-right corner of the landing page. Clicking **×** hides the button for good; this is stored in `localStorage` as `isola_install_dismissed`. Delete that key, or use the address-bar icon, if you hid it by mistake.

   The button only appears when Chromium offers an install prompt. Chromium decides when to offer one (based on engagement, earlier dismissals, or whether the app looks installed already). When it does not, use the address-bar icon or **⋮ → Install isola**. Firefox and Safari cannot install web apps, and an installed window does not show the button.
3. The installed window opens at `/`. Its title bar follows the dark/light setting.

Behind a reverse proxy, pass `/manifest.webmanifest` and `/icons/*` through to isola. If the proxy rewrites them to `index.html`, the app cannot be installed and no error is shown. Chromium caches app icons per install, so after an upgrade that changes the icon, uninstall and reinstall the app.

## Optional: customize

Copy the example environment file and edit it. Each variable is described in the file, and anything you leave unset keeps its default.

```bash
cp .env.example .env
# edit .env, then:
docker compose up --build
```

See [Configuration](configuration.md) for every setting.

## Optional: CLI shortcuts

With [Just](https://github.com/casey/just) installed you can use the repository's shortcuts:

```bash
brew install just          # macOS
just up                    # docker compose up --build -d
just logs                  # docker compose logs -f
just down                  # docker compose down
```

## Working on isola

For UI and Go development you need Go 1.26+, Node 22+ and Just:

```bash
cp .env.example .env
just setup                  # npm install + go mod tidy + build frontend
just build-backend          # API-only binary (`backend/isola` from cmd/server)
just test-backend           # go test ./...
```

`just build-backend` does not include the UI. The Compose image (`isola`) and `scripts/dev-rebuild.sh` (`backend/isola-su`) build `cmd/single-user`, which embeds `frontend-dist`. See [Binaries](binaries.md) for binary names and helper tools.

`just up` starts the full dev stack (nginx, Vite dev server and backend) from [`deploy/docker-compose.yml`](../deploy/docker-compose.yml).

## Optional: MCP for AI agents

Set `ISOLA_MCP_ENABLED` and `ISOLA_MCP_TOKEN` in `.env`, restart, and point an MCP client at `POST /mcp` with `Authorization: Bearer <token>`. See [Automation](automation.md#mcp-model-context-protocol) for the tools, a smoke test, and the difference between a snapshot and a screenshot.

## Optional: require a token to create sessions

By default, anyone who can reach port `8080` can call `POST /api/sessions`, and each call can start a container. On a shared or public host, set `ISOLA_API_TOKEN` and `RATE_LIMITING_ENABLED=true` in `.env`, restart, and read [Security](security.md). The landing page still loads. When `/api/config` reports `create_auth_required: true`, the UI sends the token stored in `localStorage.isola_api_token`.

## Next steps

- [Binaries](binaries.md): the host process, the streamer and local build names.
- [Configuration](configuration.md): sessions, DNS, warm pool, API and MCP tokens.
- [API reference](api.md): create and control sessions from code.
- [Transport](transport.md): the video/audio WebSocket (H.264, Opus, adaptive bitrate).
- [Automation](automation.md): MCP tools and the session input WebSocket.
- [Deployment](deployment.md): running behind TLS in production.
