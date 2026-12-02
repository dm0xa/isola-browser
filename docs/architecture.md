# Architecture

isola is one Go process that starts and stops short-lived browser containers through Docker. It serves three things on one port: the web UI, a REST API and a WebSocket relay.

```mermaid
flowchart TD
    User([Browser]) -->|HTTP + WS, one port| Backend
    subgraph Backend[isola process]
        API[REST API]
        Proxy[WebSocket relay]
        Orch[Container orchestrator]
        Store[(Session store)]
    end
    Orch -->|docker run, browser-net| Node[Session container]
    subgraph Node[Session container]
        Electron[Electron + offscreen Chromium]
        Streamer[isola-streamer :5900]
        Electron --> Streamer
    end
    Proxy <-->|H.264 / JSON input| Streamer
```

## Components

| Component | Technology | Role |
| :--- | :--- | :--- |
| Frontend | React 19, Vite, TypeScript, Tailwind | Single-page app, embedded in the Go binary. |
| API | Go (`chi` router) | REST endpoints for sessions and shares. |
| WS relay | Go (`gorilla/websocket`) | Relays traffic both ways between the viewer and the container's streamer. |
| Orchestrator | Go (Docker client) | Creates, inspects and removes session containers with the security flags applied. |
| Session store | In memory | Session routing and metadata, with a time-to-live per session. |
| Session container | Debian, Electron, `isola-streamer` | Captures offscreen Chromium, encodes H.264, streams it over WebSocket, relays CDP. |

## Containers

Two images are built:

- `isola`: the isola process (UI, API, WebSocket relay), built from `backend/cmd/single-user`.
- `isola-browser:electron`: the per-session browser (offscreen Electron/Chromium and `isola-streamer`).

The seccomp profile is [`browsers/isola-base/seccomp.json`](../browsers/isola-base/seccomp.json). It is a file mounted into `isola`, not an image.

For each session, the orchestrator runs one `isola-browser:electron` container on the `browser-net` Docker network:

- `browser-net` is a bridge network that the backend also joins. Containers on it cannot talk to each other, so a compromised container cannot reach other sessions.
- The streamer listens on `5900` and the CDP relay on `9223`. Both are published on the host's `127.0.0.1` only, so nothing outside the machine can reach them.
- Outbound traffic is limited by `iptables` and `ip6tables` rules inside the container to HTTP, HTTPS, DNS and NTP. Private (RFC1918 and ULA) addresses are blocked.
- Ports 5900 and 9223 accept connections from the backend only. Chromium's debugger listens on `127.0.0.1` inside the container.

See [Security](security.md) for the full list of protections.

## Request flow

1. The user opens the UI and enters a URL.
2. `POST /api/sessions` creates a session record and asks the orchestrator for a container. It starts a new one or takes a pre-started one from the [warm pool](configuration.md#warm_pool).
3. The container starts, Electron starts the offscreen browser, and `isola-streamer` starts encoding H.264.
4. The viewer opens `/ws/{sessionId}` with `channel=isola` for video and a second socket with `channel=input` for input. The relay forwards both to the streamer.
5. When the session ends or expires, the orchestrator stops the container and the session record is deleted.

## Resource capture

Capture is off by default. A recording is started while the session runs (`POST /api/sessions/{id}/capture/start`, which the backend forwards to the streamer's `POST /capture/start`), because a warm container is configured before its session exists.

1. The streamer already reads each finished response body to compute the SHA-1 shown in the viewer. While recording, it also computes SHA-256 from the same bytes and writes the body to `/home/isolauser/capture/<session_id>/files/…` in a host/path folder tree (written to a temp file, then renamed), and appends an entry to a manifest. Nothing is downloaded twice and no extra CDP calls are made.
2. Every 10 seconds the control plane reads that manifest, downloads new files over the loopback streamer port, checks each SHA-256, and writes them to `$ISOLA_DATA_DIR/captures/<session_id>/files/…`. A body already stored for another URL is hard-linked instead of copied, and `index.txt` is updated. `FinalizeRunningSession` does a last download before the container is stopped.
3. No host folder is mounted into the sandbox, and its root filesystem stays read-only. Files leave through the same HTTP proxy path used for recon and the request graph.
4. After the session ends, the control plane serves the archive using an archive key created when recording started. Files are never served from the isola origin and are always sent as downloads.

## Streaming

- **Video:** Electron compositor → `isola-streamer` → ffmpeg H.264 (Annex-B) over WebSocket → browser `WebCodecs VideoDecoder` → canvas, with an MSE fallback. Bitrate scales with the capture resolution.
- **Audio:** Opus → `WebCodecs AudioDecoder` → `AudioContext`.
- **Input:** JSON over the `channel=input` socket → streamer → CDP `Input.*`.
- **Clipboard:** both directions, through the streamer and CDP.
- **Network monitor:** when a session is created with `network_monitor`, CDP network events are sent to the viewer's Network tab. The streamer keeps the recent log: `GET /network` returns it as JSON and `GET /graph.png` draws it as an image. The control plane exposes these as `GET /api/sessions/{id}/network` and `GET /api/sessions/{id}/graph.png`, and MCP as `get_network` and `resource_graph`.

[Transport](transport.md) covers the packet layout, `stream_init` / `stream_reset`, adaptive bitrate and writing your own viewer. [Binaries](binaries.md) covers host and container binaries and local build names.
