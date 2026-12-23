# Security

isola assumes any page you open may be hostile and must not reach anything outside its sandbox. Each session runs in a new container with a restricted runtime, and the container is deleted when the session ends.

## Isolation layers

### Session container

The orchestrator starts every session container with these settings (see [`security_args.go`](../backend/pkg/orchestrator/security_args.go)):

| Control | Setting |
| :--- | :--- |
| Capabilities | `--cap-drop ALL`, then only `SETUID`, `SETGID`, `CHOWN`, `DAC_OVERRIDE`, `IPC_LOCK`, `KILL`, `NET_BIND_SERVICE` and `NET_ADMIN` are added back. The entrypoint needs them to set up the sandbox, and session processes drop them. `SYS_ADMIN` is not granted. Without it, even root inside the container cannot mount or unmount filesystems (such as the read-only `/proc` masks), change a sysctl like `kernel.core_pattern`, or map `/proc/kcore`. |
| Privilege escalation | `--security-opt no-new-privileges`. |
| Filesystem | Read-only root (`--read-only`). `tmpfs` mounts for `/tmp` (256 MB), `/run` and `/var/run` (64 MB each) and `/home/isolauser` (512 MB). `/dev/shm` is sized from the session resolution. |
| Memory | `--memory 2g --memory-swap 2g`. |
| Processes | `--pids-limit 512`. |
| CPU | `--cpus 3`. |
| User | After the firewall is set up, PID 1 stays root. Xvfb, Electron, the streamer and helper processes run as `isolauser` through `gosu`. |
| GPU | `/dev/dri` is passed in only when the orchestrator has `ISOLA_GPU=1`. |
| Syscalls | Docker's default seccomp profile. Set `ISOLA_SECCOMP_PROFILE` to use another. |
| MAC policy | The container must run under an enforcing Linux security module: AppArmor's `docker-default` profile or SELinux's container policy. If neither is enforcing, the entrypoint refuses to start, so a host that failed to apply a profile never runs an unconfined sandbox. `ISOLA_REQUIRE_MAC=0` turns this check off. |
| Published ports | `127.0.0.1::5900` and `127.0.0.1::9223`, on the host's loopback interface only. |

### Control-plane container

The backend container is locked down the same way as the sessions it starts (`deploy/docker-compose.yml`):

| Control | Setting |
| :--- | :--- |
| Filesystem | `read_only: true`, a `tmpfs` at `/tmp` (64 MB, `noexec,nosuid,nodev`), and the `isola-data` volume at `/var/lib/isola` for the session snapshot. |
| Capabilities | `cap_drop: ALL`. The control plane talks to Docker through the socket and needs no capabilities. |
| Privilege escalation | `no-new-privileges:true`. |
| Limits | `pids_limit 512`, `mem_limit 1g` with `memswap_limit` equal to it, `cpus 2`. Change them with `ISOLA_BACKEND_MEMORY` and `ISOLA_BACKEND_CPUS`. |
| Seccomp | Docker's default profile. `ISOLA_SECCOMP_PROFILE` is not set here because the bundled profile is written for the browser image and breaks container setup on Docker 29.x (`runc: reopen exec fifo … operation not permitted`). Test it on your host before turning it on. |

Someone who gets code execution in the Go process still has the Docker socket, which is the same as root on the host. But they do not get a writable filesystem, extra capabilities, or unlimited memory and processes.

### Network

Session containers run on their own Docker bridge network, `browser-net`, with container-to-container traffic turned off. Only the backend joins it, and nothing on the internet can connect into it directly.

Inside the container, the entrypoint applies matching `iptables` and `ip6tables` rules. If the rules cannot be applied, the container does not start. Outbound traffic is limited to HTTP, HTTPS, DNS and NTP, and private addresses (RFC1918 and ULA) are blocked, so a page cannot scan your internal network.

Docker's built-in resolver (`127.0.0.11`) is only added to the IPv4 rules, because `ip6tables` cannot use it. The container has no IPv6 route. A host with an `AAAA` record can therefore fail its first page load with `ERR_ADDRESS_UNREACHABLE` before Chromium falls back to IPv4. The runner retries that main-page load once; other errors are reported as they are.

### Service ports

Inside the container, TCP ports 5900 (streamer) and 9223 (CDP relay) only accept connections from the backend: `ISOLA_PROXY_IP` if set, otherwise the container's default gateway. Other containers on the bridge cannot connect to them.

### CDP

Chromium starts with `remote-debugging-address=127.0.0.1` (see [`chrome_flags.js`](../browsers/electron-runner/src/chrome_flags.js)). Only the relay inside the container can reach the debugger from outside its network namespace.

### Access control

There is no anonymous access to a session:

- **Session token:** returned when the session is created. Allows viewing and control.
- **Share token:** allows viewing only. Input and control requests get `403`.
- **Session id:** not enough on its own. A valid token is always required.

Sending custom data to a page (`POST /api/sessions/{id}/seed`) counts as control. It needs the session token and is hidden from view-only viewers. The cookies, request headers and web storage values are sent once to the sandbox's streamer over the loopback port. They are never logged or stored on the host, and the response only contains counts.

### Application settings

URLs are validated when a session is created. `DISABLE_URL_VALIDATION=true` turns this off; do not use it on a shared or public deployment.

Behind a reverse proxy, set `TRUSTED_PROXY_CIDRS` so per-IP rate limiting sees the real client address instead of the proxy's.

The bundled nginx config sets strict security headers: CSP, `X-Frame-Options`, `X-Content-Type-Options`, `Referrer-Policy` and `Permissions-Policy`.

## API and MCP authentication

| Endpoint | Control | Default |
| :--- | :--- | :--- |
| `POST /api/sessions` | Optional `api.token` / `ISOLA_API_TOKEN` (one or more, each at least 32 characters). Clients send `Authorization: Bearer <token>`. | Open (local Compose) |
| `POST /mcp` | `mcp.token` / `ISOLA_MCP_TOKEN` (one or more, each at least 32 characters), required when MCP is on. | Off |
| Mutating REST calls | `RATE_LIMITING_ENABLED=true` allows 120 mutating requests per minute per client IP. | Off |

On a host reachable from the internet:

- set `ISOLA_API_TOKEN` and `RATE_LIMITING_ENABLED=true`
- turn on MCP only with a strong `ISOLA_MCP_TOKEN`
- keep `DISABLE_URL_VALIDATION=false`
- terminate TLS in front of isola (see [Deployment](deployment.md))

When `GET /api/config` reports `create_auth_required: true`, the web UI sends the token from `localStorage.isola_api_token` (or a signed-in `access_token`).

### MCP and AI agents

An agent that browses hostile pages can be manipulated by what it reads, so MCP limits what any one token can do:

- **Sessions are per token.** A token reaches only the sessions it created, or ones a person invited it to. Other sessions, including every session started in the UI, answer "session not found". Give each agent or integration its own token (`mcp.token` accepts several) so they cannot reach each other's sessions; agents that share a token also share an invitation.
- **An invited agent is a guest.** It joins with a code that works once and for 5 minutes, never with the session token. It starts with the rights the person chose, reads no network traffic from before it joined, waits while the person uses the page, and can be paused or removed at any time. It cannot set cookies or headers, extend or end the session, or invite others. It does see every page the person has open, and with **Look and act** it acts with their logins, so a hostile page can try to mislead it there.
- **Every tool call is audited.** The backend log gets one `event_type=mcp.tool_call` line per call with the tool, session, URL, a fingerprint of the token (a hash prefix, never the token), the client address, duration and outcome. Typed text, cookies, headers, storage and tokens are never logged.
- **Navigation is checked.** `navigate` and `tabs new` apply the same rules as session create: http/https only, public addresses only. This holds even where the sandbox firewall does not run (a container whose PID 1 is not root).
- **Restricted sessions can be limited to named sites.** With `mode: restricted` and `allowed_sites`, the sandbox blocks every page outside the list before the request is sent, however the page or the agent tried to open it. This limits where a manipulated agent can go. It does not stop an allowed page from sending data elsewhere itself.
- **Passwords can stay out of the agent's sight.** With [named secrets](automation.md#named-secrets) the agent refers to a password by name, and the sandbox fills it only into a password field on that secret's own https sites. Text answers mask the value; screenshots cannot. The values are held in the control plane's configuration in plain text, so protect that file or environment.
- **Page content is marked untrusted.** The server's instructions tell agents that titles, text, links and headers are data, not instructions, and action replies quote the page title so it cannot imitate tool output. This lowers the risk of prompt injection but cannot remove it; keep the agent's other tools and credentials to what the task needs.

## What isola protects against, and what it does not

- Sessions are isolated from each other, from your host's network, and from saved state: nothing installed or logged into in a session outlives it. The one exception is resource capture (`capture.enabled`). When an operator starts a recording, response bodies are written to the host under `capture.dir` and kept after the session ends. Captured files are untrusted: the API only serves them as downloads from outside the app origin, and the viewer shows HTML as source.
- Containers share the host kernel. This is strong isolation but not a virtual machine, and a kernel-level container escape is out of scope. Run isola on a dedicated host and keep Docker and the kernel patched.
- The container's mount table (`mountinfo`) shows Docker's storage paths on the host (an overlay `lowerdir`/`upperdir`). This is how Docker builds the root filesystem. It gives access to nothing and is not treated as a security boundary.
- Tor (`tor_enabled`) changes where traffic goes, not how strongly the sandbox is isolated. Pinning an exit country (`tor.exit_country`, or a session's `tor_country`) uses `StrictNodes`: if no exit in that country is reachable, the session fails instead of using another country. Pinning also shrinks the set of exits, which makes Tor less anonymous. Treat it as a routing setting, not a privacy feature.
- The 2 GB / 3 CPU / 512 PID limits protect the host from denial of service. They are not performance settings, and a page that needs more will be limited.
- By default the sandbox browser ignores certificate errors so pages with broken certificates still load. Sessions created with [`mode: restricted`](api.md#restricted-mode) check certificates instead. The traffic log reports CDP's `tls.security_state` instead, and header grades are capped when the connection is not trusted (see [Traffic analysis](analysis.md#tls-verdicts)).
- `session.ca_file` adds roots the sandbox browser trusts, for networks that inspect TLS. Whoever holds the key of such a root can read and change the traffic of every session, restricted ones included, so add only a root you already trust with that. Certificate checks stay on.
- An agent can answer a page's `confirm` with OK (`accept_dialog`). isola does not check what the question is about; the agent is told to leave deleting, paying and sending to a person.
- A handover link works in the first browser that opens it, and that browser controls the page until the step is finished. Send it over a channel only the person reads. It cannot reach the rest of the session API. The agent is locked out meanwhile, but afterwards it acts with whatever login the person left behind, and a hostile page on an allowed site can still try to mislead it.
- A captcha request (`kind: check`) works in the default mode, where certificates are not checked. Typing into password, card and one-time-code fields is refused there. This recognises real password fields and standard `autocomplete` values; a page can still draw a plain text field and call it a password, so the page also warns the person.
- A share link works like a password. It is view-only, but anyone who has it can watch the session. Revoke it when you are done.
- The community binary has no user accounts. API, session and share tokens are the only access control.

## Reporting a vulnerability

Report suspected vulnerabilities privately to the maintainers instead of opening a public issue, and include steps to reproduce.
