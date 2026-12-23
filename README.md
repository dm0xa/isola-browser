<div align="center">

<img src="./docs/images/logo.svg" alt="isola logo" width="120" />

# isola

Throwaway browser sandboxes for hostile pages, and for the AI agents that browse them.

[![CI](https://img.shields.io/github/actions/workflow/status/dm0xa/isola-browser/ci.yml?branch=main&style=flat-square&label=CI)](https://github.com/dm0xa/isola-browser/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/dm0xa/isola-browser?style=flat-square)](https://github.com/dm0xa/isola-browser/releases)
[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![Docker](https://img.shields.io/badge/Docker-24%2B-2496ED?style=flat-square&logo=docker&logoColor=white)](https://www.docker.com/)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg?style=flat-square)](LICENSE)
[![Buy Me a Coffee](https://img.shields.io/badge/Buy%20Me%20a%20Coffee-support-FFDD00?style=flat-square&logo=buymeacoffee&logoColor=black)](https://buymeacoffee.com/dm0xa)

[Overview](#overview) ·
[Quick start](#quick-start) ·
[AI agents & MCP](#ai-agents--mcp) ·
[Use cases](#use-cases) ·
[Traffic analysis](#traffic-analysis) ·
[Isolation](#isolation-model) ·
[REST API](#rest-api) ·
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

AI agents get the same sandbox. isola has a built-in [MCP server](#ai-agents--mcp),
so an agent can open a page, read it, click through it and report what it loaded,
without touching your own browser. You can also invite it into a session you
opened and watch it work, or step in when it needs a person.

Alongside the stream, isola records:

- every request, with response headers, source IP and TLS verdict
- redirect chains, with status and TTFB per hop
- tracker and beacon labels, first/third-party split and risk flags

and provides on-demand host recon (passive DNS/PTR/ASN, bounded active probes),
response-body capture, request-graph PNGs, view-only share links, and a REST API
for scripted triage.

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

## AI agents & MCP

isola serves [MCP](https://modelcontextprotocol.io/) at `POST /mcp`, on the same
port as the UI. Any client that speaks MCP over Streamable HTTP can use it.

### Connect your agent

**1. Turn MCP on.** It is off by default and needs a token of at least 32
characters. With Compose, in the repository folder:

```bash
ISOLA_MCP_TOKEN=$(openssl rand -hex 32)
printf 'ISOLA_MCP_ENABLED=true\nISOLA_MCP_TOKEN=%s\n' "$ISOLA_MCP_TOKEN" >> .env
docker compose up -d --build
```

Installed with the script? Put the same two settings in
[`isola.env`](./docs/deployment.md#run-without-compose), then restart the service
(Linux) or run the installer again (macOS).

**2. Add it to your client.** For Claude Code, in the same terminal:

```bash
claude mcp add --transport http isola http://localhost:8080/mcp \
  --header "Authorization: Bearer $ISOLA_MCP_TOKEN"
```

For Cursor and other clients that use an `mcpServers` file:

```json
{
  "mcpServers": {
    "isola": {
      "url": "http://localhost:8080/mcp",
      "headers": { "Authorization": "Bearer <your token>" }
    }
  }
}
```

**3. Ask for something.** For example:

> Use isola to open https://example.com. Tell me where it redirects, which third
> parties it contacts, and show me a full-page screenshot.

### What an agent can do

| | Tools |
| :--- | :--- |
| **Read a page** | Visible text with headings and tables, a compact list of elements, links, screenshots of the window or the whole page |
| **Use a page** | Click, hover, type, fill a whole form in one call, press keys, scroll, switch tabs, wait for text or for the network to go quiet. Each click answers with what changed |
| **Investigate a page** | Network log, headers, redirect chains, trackers, security-header grade, DNS and ASN lookup, request graph |
| **Work with a person** | Ask for help with a captcha or a sign-in, join a session you opened, ask for permission to act |
| **Shape the session** | Tor with a chosen exit country, cookies, headers and web storage, a fixed list of allowed sites |

The [MCP usage guide](./docs/skills/isola-mcp-usage/SKILL.md) lists every tool
with its arguments and has recipes. It is written for agents, so you can hand it
to yours as a skill.

### You and the agent in one browser

**The agent asks you.** When it meets a captcha, it sends you a link. You solve
the captcha on the live page, press **Done**, and it carries on in the same
session. isola does not solve captchas itself.

```mermaid
sequenceDiagram
    participant A as AI agent
    participant I as isola
    participant P as You
    A->>I: request_human "Solve the captcha"
    I-->>A: link
    A->>P: passes you the link
    P->>I: solve it on the live page, press Done
    Note over A,I: the agent cannot see or use the page meanwhile
    I-->>A: the person is done
    A->>I: carries on in the same session
```

**You ask the agent.** In a session you opened, choose **Invite an agent** in the
**⋮** menu and paste the copied sentence into its chat. You decide whether it may
only look, or look and act. **Pause** and **Remove** stay in the toolbar, and its
actions wait while you use the page.

> [!NOTE]
> Invitations, captcha requests and full-page screenshots are newer than v1.12.1.
> Until the next release, [build from source](#quick-start) to use them.

### Limits on the agent

- **Its own sessions only.** A token reaches the sessions it created or was
  invited to. Give each agent its own token.
- **Allowed sites.** A restricted session checks certificates and can be limited to
  the sites you name, including through links and redirects.
- **Passwords by name.** In a restricted session, an agent can fill in a
  password you defined on the server without seeing it. isola puts it only into
  a password field on that password's own sites. A screenshot can still show a
  password that the page reveals.
- **A log of every call.** Tool, session and URL are logged, never typed text or
  tokens.

A hostile page can still try to mislead an agent that reads it. isola marks page
content as untrusted, which lowers that risk but does not remove it.

Read more: [Automation / MCP](./docs/automation.md) ·
[MCP and AI agents: security](./docs/security.md#mcp-and-ai-agents)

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
| AI agent that reads untrusted pages | MCP tools in a throwaway container, away from your browser and LAN |
| Agent that needs a person for one step | Captcha and sign-in requests, then it carries on in the same session |
| AI agent work that needs a sign-in or a fixed list of sites | Restricted mode: certificates checked, limited to the sites you name |

---

## How it works

```mermaid
flowchart LR
    U["Your browser tab"] -- "WebSocket<br/>H.264 video + input" --> CP["isola control plane<br/>(Go, :8080)"]
    A["AI agent"] -- "MCP<br/>POST /mcp" --> CP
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

## REST API

Everything the UI does is available over REST (`/api/sessions/...`, OpenAPI at
`GET /api/openapi.json`). For AI agents, use [MCP](#ai-agents--mcp). Raw CDP and
WebDriver are never exposed.

Read more: [API reference](./docs/api.md)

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
