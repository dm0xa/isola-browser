<div align="center">

<img src="./docs/images/logo.svg" alt="isola logo" width="120" />

# isola

Throwaway browser sandboxes for hostile pages.

[![CI](https://img.shields.io/github/actions/workflow/status/dm0xa/isola-browser/ci.yml?branch=main&style=flat-square&label=CI)](https://github.com/dm0xa/isola-browser/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/dm0xa/isola-browser?style=flat-square)](https://github.com/dm0xa/isola-browser/releases)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![Docker](https://img.shields.io/badge/Docker-24%2B-2496ED?style=flat-square&logo=docker&logoColor=white)](https://www.docker.com/)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg?style=flat-square)](LICENSE)
[![Buy Me a Coffee](https://img.shields.io/badge/Buy%20Me%20a%20Coffee-support-FFDD00?style=flat-square&logo=buymeacoffee&logoColor=black)](https://buymeacoffee.com/dm0xa)

[Overview](#overview) ·
[Quick start](#quick-start) ·
[Use cases](#use-cases) ·
[Traffic analysis](#traffic-analysis) ·
[Isolation](#isolation-model) ·
[API & MCP](#api--mcp) ·
[Docs](#documentation)

<img src="./docs/images/landing-page.png" alt="isola landing page with a URL field and an Open button" width="860" />

</div>

---

## Overview

isola opens an untrusted page in a single-use Docker container running Chromium,
streams the browser to your tab as H.264 over a WebSocket, and destroys the
container when you close it. The page never gets your cookies, saved logins or
LAN access. The design follows one rule: the browser you are looking at must
never be yours.

Alongside the stream, isola records:

- every request, with response headers, source IP and TLS verdict
- redirect chains, with status and TTFB per hop
- tracker and beacon labels, first/third-party split and risk flags

and provides on-demand host recon (passive DNS/PTR/ASN, bounded active probes),
response-body capture, request-graph PNGs, view-only share links, and REST and
MCP interfaces for scripted triage.

---

## Quick start

**Installer.** Downloads the `isola` binary, verifies its SHA-256 against
`checksums.txt`, can install a systemd unit or LaunchAgent, pulls the sandbox
image (`ghcr.io/dm0xa/isola-browser:v<version>`), and reports whether the host
enforces an LSM profile.

```bash
curl -fsSL https://raw.githubusercontent.com/dm0xa/isola-browser/main/scripts/install.sh | bash
```

Prefer to read it first? Pipe it to `less`, or follow the
[manual install](./docs/deployment.md#manual-install).

**From source.** Needs BuildKit and Compose v2.

```bash
git clone https://github.com/dm0xa/isola-browser.git
cd isola-browser
docker compose up --build
```

Then open <http://localhost:8080> and enter a URL.

<details>
<summary><b>Host requirements</b></summary>

- Docker 24+ with the `docker` CLI on `PATH` and access to `/var/run/docker.sock`
- The `browser-net` bridge network
- An enforcing AppArmor or SELinux profile on the host

See [Getting started](./docs/getting-started.md) and
[Deployment](./docs/deployment.md) for details.

</details>

---

## Use cases

| Use case | Features |
| :--- | :--- |
| Phishing triage | Redirect chain, TLS verdict, header posture, cookie jar, optional Tor |
| Tracker and drive-by analysis | Request graph, resolved IPs, tracker labels, risk flags, console |
| Infrastructure recon | Passive DNS/ASN, bounded probes (`robots.txt`, `security.txt`, favicon hash) |
| Review behind a login | Seed cookies, headers and web storage without exporting your own session |
| Save everything a page loaded | Record every response the page loads (HTML, scripts, images, API calls) and export it as a zip |
| Evidence for a ticket | Response-body archive, `graph.png`, screenshots, view-only share link |
| Scripted triage | REST traffic log and MCP tools; no raw CDP |
| Locale-dependent pages | Per-session timezone and locale |
| AI agent work that needs a sign-in or a fixed list of sites | Restricted mode: certificates checked, limited to the sites you name |

---

## How it works

```mermaid
flowchart LR
    U["Your browser tab"] -- "WebSocket<br/>H.264 video + input" --> CP["isola control plane<br/>(Go, :8080)"]
    CP -- "Docker API" --> C
    subgraph C["Disposable sandbox container"]
        S["isola-streamer<br/>capture · encode · CDP · input"] --- B["Offscreen Chromium"]
    end
    B -- "HTTP / HTTPS / DNS / NTP only<br/>(optional Tor)" --> I(("Internet"))
```

A Go control plane creates one container per session, relays video and input
over a WebSocket, and removes the container on close. No VNC, no WebRTC, and raw
CDP is never exposed to the client. More in
[Architecture](./docs/architecture.md) and [Transport](./docs/transport.md).

---

## Traffic analysis

The Analysis panel under the stream shows every request with headers, source IP
and TLS verdict, plus redirect chains, a request graph, per-host summaries,
tracker labels, console output, cookies and on-demand host recon. Requests on
IP-literal hosts, plain `http`, risky TLDs, random-looking names or odd ports are
flagged. Response bodies can be recorded to an archive, and sessions can be
handed off with a view-only share link.

| Requests: flags on the row | Row detail: 301 → 302 chain, TTFB, saved hash |
| :---: | :---: |
| ![Request list](./docs/images/demo-analysis-network.png) | ![Redirect chain and failure detail](./docs/images/demo-analysis-redirects.png) |
| **Request graph: pages, hosts, exfil node in red** | **Headers, posture and TLS verdict** |
| ![Request graph](./docs/images/demo-analysis-graph.png) | ![Document headers and posture](./docs/images/demo-analysis-headers.png) |
| **Trackers, beacons and cookie families** | **Passive DNS and bounded probes** |
| ![Tracker inventory](./docs/images/demo-analysis-trackers.png) | ![Recon results](./docs/images/demo-analysis-recon.png) |
| **Cookie jar the page planted** | **Console errors and mixed content** |
| ![Cookies](./docs/images/demo-analysis-cookies.png) | ![Console output](./docs/images/demo-analysis-console.png) |

Screenshots use demo data: `*.example` hosts, TEST-NET addresses and a documentation ASN. No live host was visited.

Read more: [Traffic analysis and evidence](./docs/analysis.md)

## Isolation model

Each session gets its own container with a read-only rootfs, all capabilities
dropped except the few the entrypoint needs (no `SYS_ADMIN`), `no-new-privileges`,
hard memory/CPU/PID caps, and fail-closed `iptables`/`ip6tables` egress that
allows only HTTP, HTTPS, DNS and NTP and blocks private ranges. The container
refuses to start without an enforcing AppArmor or SELinux profile, and its
internal ports are published to loopback only. Containers share the host
kernel: this is process isolation, not a VM.

Read more: [Security model](./docs/security.md)

## API & MCP

Everything the UI does is available over REST (`/api/sessions/...`, OpenAPI at
`GET /api/openapi.json`) and, when enabled with a token, over MCP at `POST /mcp`.
Raw CDP and WebDriver are never exposed.

Read more: [API reference](./docs/api.md) · [Automation / MCP](./docs/automation.md) · [MCP usage guide](./docs/skills/isola-mcp-usage/SKILL.md)

## Deployment

Budget about 2 GB RAM and 1–2 vCPU per concurrent session and cap concurrency
with `ISOLA_MAX_SESSIONS`. Before exposing isola beyond localhost, set
`ISOLA_API_TOKEN`, enable rate limiting and terminate TLS in front of it.

Read more: [Deployment](./docs/deployment.md) · [Configuration](./docs/configuration.md)

---

## Documentation

| Start here | Reference | Internals |
| :--- | :--- | :--- |
| [Getting started](./docs/getting-started.md) | [API](./docs/api.md) | [Architecture](./docs/architecture.md) |
| [Deployment](./docs/deployment.md) | [Automation / MCP](./docs/automation.md) | [Transport](./docs/transport.md) |
| [Configuration](./docs/configuration.md) | [MCP usage guide](./docs/skills/isola-mcp-usage/SKILL.md) | [Third parties](./docs/third-parties.md) |
| [Security model](./docs/security.md) | [Troubleshooting](./docs/troubleshooting.md) | [Docs index](./docs/README.md) |

---

## Contributing & security

See [CONTRIBUTING.md](CONTRIBUTING.md) for development setup and conventions.
Report vulnerabilities privately as described in [SECURITY.md](SECURITY.md).
Release notes are in [CHANGELOG.md](CHANGELOG.md).

## License

isola is released under the [MIT License](LICENSE).
