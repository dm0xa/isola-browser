# API reference

The REST API is served from the same origin as the UI, under `/api`. Requests and responses are JSON unless noted otherwise. The OpenAPI 3.0 document at `GET /api/openapi.json` has every field; when this page and the OpenAPI document disagree, the OpenAPI document wins.

Base URL for a local deployment: `http://localhost:8080`.

## Authentication

| Scope | How |
| :--- | :--- |
| Public | `GET /api/config`, `GET /api/share/{token}`, `/api/handover/{token}` (which has its own key) and `GET /api/openapi.json` need no credentials. |
| Creating a session | `POST /api/sessions` is open by default. When `api.token` / `ISOLA_API_TOKEN` is set (one or more tokens, each at least 32 characters), it requires `Authorization: Bearer <token>`. |
| Session owner | Every other session endpoint needs the session token returned when the session was created, sent in the `X-Session-Token` header. The `?session_token=` query parameter is only accepted when opening `/ws/{sessionId}`, never on the HTTP API, because tokens in URLs end up in proxy logs, browser history and `Referer` headers. |
| MCP | When MCP is on, `POST /mcp` requires `Authorization: Bearer <token>` (`mcp.token` / `ISOLA_MCP_TOKEN`, one or more, each at least 32 characters). These are separate from the API tokens unless you choose to use the same value. |

## Endpoints

| Method | Path | Auth | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/config` | none | Feature flags and settings for the client: resolutions, transports, version, and when set, `create_auth_required`, `tor_exit_country`, `network_log_max_entries`, `intel_enabled`, `capture_enabled` and `mcp_enabled`. |
| `POST` | `/api/sessions` | optional bearer | Create a session. |
| `GET` | `/api/sessions/{id}` | session | Session details, including `cdp_url`. |
| `PATCH` | `/api/sessions/{id}` | session | Extend the session. |
| `POST` | `/api/sessions/{id}/resize` | session | Change the capture resolution. |
| `POST` | `/api/sessions/{id}/audio` | session | Turn audio on or off. |
| `POST` | `/api/sessions/{id}/seed` | session | Send cookies, request headers and web storage to the running page. |
| `GET` | `/api/sessions/{id}/graph.png` | session | Draw the session's requests as a PNG graph (`theme`, `direction`, `expand`, `type`, `failed`, `scale`, `width`, `height`, `origin`, `caption`). |
| `GET` | `/api/sessions/{id}/screenshot.png` | session | A PNG of the visible part of the page, or of the [whole page](#screenshot) with `full_page=1`. |
| `GET` | `/api/sessions/{id}/intel` | session | Recon for a host: passive DNS/ASN lookups and/or limited active probes (`host`, `ips`, `mode`, `checks`). |
| `GET` | `/api/sessions/{id}/network` | session | The network log: every request with headers, TLS verdict, redirects and tracker labels (`type`, `host_contains`, `url_contains`, `limit`). Same data as MCP `get_network`. |
| `DELETE` | `/api/sessions/{id}` | session | End the session. |
| `POST` | `/api/sessions/{id}/capture/start` | session | Start recording downloaded files. Returns `archive_id` and an `archive_key` that is only shown once. |
| `POST` | `/api/sessions/{id}/capture/stop` | session | Stop recording, copy the remaining files and return totals. |
| `GET` | `/api/sessions/{id}/capture` | session | Current recording status. |
| `GET` | `/api/captures` | optional bearer | List archives (same token rules as creating a session), plus `usage.used_bytes`, `usage.quota_bytes` (0 = no limit) and `usage.retention_days` (0 = kept forever). |
| `GET` | `/api/captures/{archiveID}` | archive key | The archive's `meta.json`, with a row per resource. |
| `GET` | `/api/captures/{archiveID}/blobs/{sha256}` | archive key | One stored file by its hash, as a download. |
| `GET` | `/api/captures/{archiveID}/files/{path...}` | archive key | One stored file by its path in the archive. |
| `GET` | `/api/captures/{archiveID}/download` | archive key | Zip of `meta.json`, `index.txt` and every stored file. |
| `DELETE` | `/api/captures/{archiveID}` | archive key or create token | Delete the archive. |
| `POST` | `/api/sessions/{id}/shares` | session | Create a view-only share link. |
| `GET` | `/api/sessions/{id}/shares` | session | List share links. |
| `DELETE` | `/api/sessions/{id}/shares/{token}` | session | Revoke a share link. |
| `POST` | `/api/sessions/{id}/agent/invite` | session | Create a one-time [invite code](#invited-agent) for an AI agent. |
| `GET` | `/api/sessions/{id}/agent` | session | The invited agent: its rights, last action and open requests. |
| `PATCH` | `/api/sessions/{id}/agent` | session | Pause it, or change what it may do. |
| `DELETE` | `/api/sessions/{id}/agent` | session | Remove it, or cancel an unused invite. |
| `POST` | `/api/sessions/{id}/agent/help` | session | Answer its request for help. |
| `GET` | `/api/share/{token}` | none | Look up the session for a share token. |
| `POST` | `/api/handover/{token}/claim` | `X-Handover-Key` | Tie a handover link to the first browser that opens it. |
| `GET` | `/api/handover/{token}` | `X-Handover-Key` | Read what an agent asks a person to do; `?version=` waits for a change. |
| `POST` | `/api/handover/{token}` | `X-Handover-Key` | Finish a handover: `{"status":"done"}` or `{"status":"failed"}`. |
| `GET` | `/api/openapi.json` | none | OpenAPI 3.0 document. |
| `WS` | `/ws/{sessionId}` | token (query) | Video and input (see [WebSocket](#websocket)). |
| `POST` | `/mcp` | bearer | MCP endpoint (see [Automation](automation.md#mcp-model-context-protocol)). |

`POST /api/sessions/{id}/share` (singular) still works but is deprecated. Use `/shares`.

## Create a session

`POST /api/sessions`

| Field | Type | Notes |
| :--- | :--- | :--- |
| `url` | string | First page to load. |
| `resolution` | string | For example `"1280x720"`. Limited by `session.max_resolution`. |
| `browser_type` | string | Accepted but ignored; there is one browser image. |
| `browser_theme` | string | `dark`, `light` or `auto`. Anything else returns `400 invalid_browser_theme`. |
| `transport` | string | Ignored; always `isola`. |
| `audio_enabled` | bool | Allow Opus audio (default `true`). Audio is only captured while a viewer has it turned on (`POST /api/sessions/{id}/audio`). `false` removes the container's audio device, so the viewer's audio button shows that there is no audio. |
| `bandwidth_kbps` | int | Maximum encoder bitrate in kbps. `0` picks one based on the resolution. Negative values return `400 invalid_bandwidth`. |
| `frame_rate` | int | Frames per second, `0` to `120` (default `30`). Other values return `400 invalid_frame_rate`. |
| `tor_enabled` | bool | Send the session's traffic through Tor. |
| `tor_country` | string | One or more two-letter country codes (ISO 3166-1) for Tor exits, comma-separated, for example `"se"` or `"se,no"`. Requires `tor_enabled` and overrides `tor.exit_country`. Only the format is checked (two letters, at most 10 codes). If no exit in the country is reachable, the session fails instead of using another country. |
| `timezone` | string | IANA timezone the page sees, for example `"Europe/Stockholm"`, checked against the host's timezone data. Unknown names return `400 invalid_timezone`. Overrides `session.timezone`. Empty uses the deployment default; if neither is set, the sandbox uses UTC. A warm container gets it applied over CDP, so setting it does not force a cold start. |
| `locale` | string | BCP-47 tag the page sees, for example `"sv-SE"`, checked against `^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})*$`. Invalid tags return `400 invalid_locale`. Sets `navigator.languages`, `Intl` formatting and `Accept-Language`. The tag is expanded the way Chrome does it (`sv-SE` → `sv-SE,sv;q=0.9,en-US;q=0.8,en;q=0.7`). Overrides `session.locale`. Empty uses the deployment default; if neither is set, the sandbox uses `en-US`. |
| `mode` | string | `hostile` (default) or `restricted`. Anything else returns `400 invalid_mode`. See [Restricted mode](#restricted-mode). |
| `allowed_sites` | string[] | Sites a `restricted` session may open, for example `["example.com"]`. See [Restricted mode](#restricted-mode). |
| `network_monitor` | bool | Send CDP network events to the viewer's Network tab. |
| `fingerprint` | string | Client fingerprint, used for rate limiting. |

`GET /api/sessions/{id}` on a Tor session also returns `tor_exit_ip` and `tor_exit_country`: the exit relay its circuit used when the session became ready, read from the sandbox's Tor control port. The country is a GeoIP estimate. Both are captured once and omitted when unknown; Tor may rotate circuits afterwards.

```bash
curl -s -X POST http://localhost:8080/api/sessions \
  -H "Content-Type: application/json" \
  -d '{"url": "https://example.com", "resolution": "1280x720", "network_monitor": true}'
```

When `ISOLA_API_TOKEN` is set:

```bash
API_TOKEN="<from .env or config>"
curl -s -X POST http://localhost:8080/api/sessions \
  -H "Authorization: Bearer $API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"url": "https://example.com"}'
```

A `401` with `"error":"unauthorized"` means the token is missing or wrong. Check that `GET /api/config` shows `create_auth_required: true`.

A `429` with the code `max_sessions_reached` means the instance has reached its `ISOLA_MAX_SESSIONS` limit. The response has a `Retry-After` header (in seconds) saying when to try again. `GET /api/config` reports the limit as `max_sessions` (`0` = no limit). isola runs several sessions at once by default, and a new session never closes the caller's other sessions, so set the limit on a shared host (see [Configuration → Cap concurrent sessions](configuration.md#cap-concurrent-sessions)).

Response:

| Field | Notes |
| :--- | :--- |
| `id` | Session id. |
| `session_token` | Owner token. Needed on every later call and on the control WebSocket. |
| `ws_url` | Relative WebSocket URL for video. |
| `cdp_url` | Kept for compatibility. Points to the input channel (`/ws/{id}?channel=input`), which uses isola's JSON input messages, not raw CDP. See [Automation](automation.md). |
| `status` | `provisioning`, `running`, `terminated` or `error`. |
| `bandwidth_kbps`, `transport`, `expires_at`, `max_expires_at`, `remaining_min`, `extend_available` | Session state. |

The session is ready to use once `status` is `running`.

If the launch fails, the session has `status: "error"` and one of these `error_code` values:

| `error_code` | Meaning |
| :--- | :--- |
| `sandbox_publish_unreachable` | The container runtime stopped forwarding published ports, so the backend cannot reach the sandbox. The container may still be running. Restart the runtime (for example `colima restart`). |
| `sandbox_exited` | The sandbox stopped by itself before its streamer answered. Usually Tor did not connect in time, or a browser process crashed. |
| `stream_not_ready` | The container kept running, but its streamer did not answer in time. |
| `mode_unsupported` | The browser image does not enforce restricted mode, usually because it is older than isola. The session is refused instead of running without its limits. Update the browser image. |
| `create_failed` | Any other launch error. |

Healthy sessions have no `error_code`.

### Restricted mode

By default a session is `hostile`: the page is assumed to be malicious, and it loads even when its certificate is broken, so you can look at it. `"mode": "restricted"` is for sites you trust, such as ones you sign in to. The sandbox is exactly the same; two things change:

- **Certificates are checked.** A page whose certificate is not trusted does not load.
- **`allowed_sites` can limit where the session goes.** Each entry is a host name and covers its subdomains. Links, redirects, scripts, forms, popups, the address bar and `navigate` cannot open a page on any other site; the request is not sent.

```bash
curl -s -X POST http://localhost:8080/api/sessions \
  -H "Content-Type: application/json" \
  -d '{"url": "https://example.com", "mode": "restricted", "allowed_sites": ["example.com"]}'
```

- Entries are plain host names with at least one dot, at most 50. A scheme, port, path, wildcard or IP address returns `400 invalid_allowed_sites`, and so does a list without `mode: restricted`. Write international names in their `xn--` form.
- The start URL must be on the list, or the request returns `400 url_outside_allowed_sites`.
- Without `allowed_sites` there is no limit. An entry that many owners share, such as `co.uk` or `github.io`, allows all of them.
- The limit covers the page in a tab. Images, scripts, requests and frames that an allowed page uses may still come from other sites, because most pages need them. An allowed page can therefore still send data elsewhere.
- Restricted sessions always start a new container, never a warm one.
- `GET /api/sessions/{id}` returns `mode` and `allowed_sites` for restricted sessions.
- The list belongs to one session. isola does not keep it for the next one.

## Control a session

```bash
TOKEN=<session_token>

# Extend (returns the new expiry, remaining minutes and viewer count)
curl -s -X PATCH http://localhost:8080/api/sessions/$ID -H "X-Session-Token: $TOKEN"

# Change resolution (resizes the sandbox window; open viewers reconnect the stream)
curl -s -X POST http://localhost:8080/api/sessions/$ID/resize \
  -H "X-Session-Token: $TOKEN" -H "Content-Type: application/json" \
  -d '{"width": 1698, "height": 1018}'

# Turn audio on or off
curl -s -X POST http://localhost:8080/api/sessions/$ID/audio \
  -H "X-Session-Token: $TOKEN" -H "Content-Type: application/json" \
  -d '{"enabled": true}'

# End the session
curl -s -X DELETE http://localhost:8080/api/sessions/$ID -H "X-Session-Token: $TOKEN"
```

A resize changes the size of the sandbox window, not just the video. The page re-lays itself out for the new size, and open viewers receive a `stream_reset` (`reason: "resize"`) followed by a new `stream_init`. Width and height must each be at least 64 and cannot be larger than the resolution the session started with, so a resize can change the shape but not add pixels. The viewer sends this call itself when you go fullscreen, resize the window, or open, move or close a docked panel.

## Send custom data to the page

`POST /api/sessions/{id}/seed` adds cookies, extra request headers and web storage to a running session. The streamer applies them over CDP before it responds, so they take effect immediately; nothing is saved for later.

```bash
curl -s -X POST http://localhost:8080/api/sessions/$ID/seed \
  -H "X-Session-Token: $TOKEN" -H "Content-Type: application/json" \
  -d '{"cookies":[{"name":"sid","value":"abc123","same_site":"lax","http_only":true}],"reload":true}'
# -> {"cookies":1,"headers":0,"storage":0,"reloaded":true}
```

| Field | Type | Notes |
| :--- | :--- | :--- |
| `cookies` | array | `name`, `value`, `domain` (or `url`), `path`, `same_site` (`strict`/`lax`/`none`), `secure`, `http_only`, `expires` (Unix seconds). Without `domain` or `url`, the session's starting host is used. Names starting with `__Host-` or `__Secure-` return `400`, because Chromium rejects them on domain cookies and these are always domain cookies. |
| `headers` | array | `name`, `value`, and optional `domains`, matched as a suffix of the page's current host. Headers apply to the whole tab: Chromium sends them on every request the tab makes, including requests to other sites. |
| `storage` | array | `kind` (`local` by default, or `session`), `origin` (leave out to use the page's current origin), `items` (a map of strings). |
| `reload` | bool | Reload the page afterwards, so cookie and header changes and single-page app startup take effect in the same call. Never assumed. It is the only field allowed on its own, for reloading after an earlier call. |

Limits per call: 50 cookies, 20 headers, 10 storage origins, a 64 KiB body, 4096 bytes per value and 256 bytes per cookie or header name. Unknown fields return `400 invalid_seed`, so a typo such as `httpOnly` is not silently ignored.

Things to know:

- Only the owner can call it (`X-Session-Token`). Share links cannot, and the viewer hides the option for them. The session must be running; one that is still starting returns `409 container_not_ready`.
- Cookies are domain cookies. They apply to the domain and its subdomains, in every tab, and stay across page loads.
- `same_site: "none"` requires `secure: true`.
- Headers are set per tab (`Network.setExtraHTTPHeaders`). A tab opened later starts without them, and a second call replaces the earlier set. `domains` only checks the page's current host; it does not limit which URLs get the header, so a credential header is still sent to other sites the tab loads. The headers are lost when the viewer's input connection reconnects (for example after switching tabs). Call it again to restore them.
- `storage` requires the page to already be on that origin. If it is not, or the page has no origin (`about:blank`), the call returns `409 seed_origin_mismatch`. Navigate there first.
- `local` storage survives reloads and new tabs. `session` storage belongs to the tab, so the streamer also adds a script that sets it again on every new page load (a reload clears it first). Each origin has one such script containing every key seeded so far: a later call adds keys and overwrites the ones it names, and keeps the rest. The script belongs to the tab, so switching tabs loses it until the next call.
- Values are never logged or stored. The request body is used once and the response only contains counts. Every response, including errors, has `Cache-Control: no-store`.
- Steps run in order: cookies, headers, storage, reload. If one fails, the rest are skipped and the error is returned, so earlier steps may already be applied. Fix the request and send it again; sending the same values twice is safe.
- If the streamer takes longer than 10 seconds, the call returns `504 seed_timeout`. An unreachable streamer returns `502 seed_failed`, and a lost CDP connection returns `502 seed_unavailable`.

## Recon intelligence

`GET /api/sessions/{id}/intel` forwards to the streamer's recon code. It only runs when called: nothing leaves the sandbox until a caller names a host, and the caller must own the session (`X-Session-Token`).

| Query | Meaning |
| :--- | :--- |
| `host` | Hostname to look up or probe. Required unless `ips` is given. URLs, ports and credentials are rejected. |
| `ips` | Comma-separated addresses to look up instead of resolving `host`. |
| `mode` | `dns` (passive), `probe` (active checks) or `all` (both). Chosen automatically if left out. |
| `checks` | Comma-separated list or `all`: `robots`, `sitemap`, `securitytxt`, `wellknown`, `favicon`. Default `robots,securitytxt,sitemap`. Every check requests the host itself; no outside service is contacted. |

Passive mode looks up IPs, PTR records, the CNAME chain, and ASN, organisation and country (from Team Cymru over DNS; WHOIS on port 43 is blocked by the sandbox firewall). Probe mode makes one limited GET request per check (8 seconds, 2 MiB, at most three redirects, all on the same registered domain) and refuses hosts that resolve to a private address. No check sends the hostname to an outside service.

The reply is limited to 4 MiB. A larger reply returns `502 intel_failed` instead of a cut-off `200`, so a successful reply is always complete.

```bash
curl -s "http://localhost:8080/api/sessions/$ID/intel?host=example.com&mode=dns" \
  -H "X-Session-Token: $TOKEN"

curl -s "http://localhost:8080/api/sessions/$ID/intel?host=example.com&mode=probe&checks=robots,favicon" \
  -H "X-Session-Token: $TOKEN"
```

The network log already contains the same analysis. Each entry from `GET /api/sessions/{id}/network` can include `headers`, `tls`, `redirects`, `posture`, `ttfb_ms`, `from_disk_cache`, `from_service_worker`, `origin_host`, `third_party`, `tracker` and `beacon`. These fields are kept when you filter with `type`, `host_contains` or `limit`.

`origin_host` is the page a request belongs to: the host of the tab's main document when the request was made. An iframe (a consent banner or payment widget, for example) belongs to its parent page, so grouping by `origin_host` gives you the pages the user actually visited, in order.

`tls.security_state` is CDP's own verdict on the connection: `secure`, `info`, `neutral`, `insecure`, `insecure-broken` or `unknown`. This matters because the sandbox browser ignores certificate errors by default. `insecure` means a certificate was sent but was not trusted. `/posture` has the same value as `tls_state`. An `insecure`, `insecure-broken` or `neutral` connection caps the header grade at `C` and adds a `note`, because headers can only be trusted as much as the connection that delivered them.

## Network log

`GET /api/sessions/{id}/network` returns everything the sandbox recorded for the session.

- With no filter, it returns the streamer's response unchanged (its own `entries` array, no `count`).
- With any filter, it returns `{"entries": [...], "count": N}`, and each returned entry keeps all its fields.

Each entry is one request: `id`, `url`, `method`, `status`, `type`, `mime`, `bytes`, `ip`, `protocol`, `failed`, `tab` and `ts`, plus the `headers`, `tls`, `redirects`, `posture`, `origin_host`, `third_party`, `tracker` and `beacon` fields described above. MCP `get_network` returns the same data with the same filters, so a script can collect a session's traffic without MCP.

| Query | Meaning |
| :--- | :--- |
| `type` | Only entries of this resource type (`Document`, `Script`, `XHR`, …), not case-sensitive. |
| `host_contains` | Only entries whose hostname contains this text. Paths and query strings are not matched. |
| `url_contains` | Only entries whose full URL contains this text. Use it to match a path, query or scheme. |
| `limit` | Maximum number of entries after filtering (1–1000). |

Invalid values (`limit=0`, `limit=ten`, a `type` longer than 64 bytes, a `host_contains` longer than 253) return `400 invalid_network_query` instead of being ignored.

The response is limited to 8 MiB. A larger log returns `502 network_failed` with an explanation instead of a cut-off `200`, so a successful reply is always complete. An unreachable streamer returns `502`, and one that does not answer within 15 seconds returns `504`. Every response has `Cache-Control: no-store`.

```bash
# Document responses whose connection was not trusted
curl -s "http://localhost:8080/api/sessions/$ID/network?type=Document" \
  -H "X-Session-Token: $TOKEN" | jq '.entries[] | select((.tls.security_state // "") | startswith("insecure"))'

# Scripts, at most 50
curl -s "http://localhost:8080/api/sessions/$ID/network?type=Script&url_contains=.js&limit=50" \
  -H "X-Session-Token: $TOKEN"
```

The viewer shows the same data in the **Analysis** panel. The MCP tools `get_headers`, `get_posture`, `get_redirects`, `get_trackers` and `get_links` return parts of this log in a more convenient form.

## Screenshot

`GET /api/sessions/{id}/screenshot.png` returns what the active tab shows as a PNG. The viewer's right-click menu uses it. With `full_page=1` the picture holds the whole page: the sandbox scrolls through it first, so that content which loads on scroll is there, and then puts the page back where it was. It is never cached.

A whole-page picture can be incomplete. The `X-Isola-Screenshot-Note` header then says why: `cut` means the page is higher than the limit of 20,000 pixels, and `inner_scroll` means the page scrolls inside one of its own elements, so only the visible part is there.

`502 screenshot_failed` means the sandbox could not take the picture, for example because its image is older than this feature.

## Resource graph image

`GET /api/sessions/{id}/graph.png` draws the session's requests as a PNG, the same summary as the viewer's **Graph** tab. It shows the starting point, the pages visited in order, the hosts each page loaded from, their resource types, and the files.

- Hosts are placed under the page that loaded them (`origin_host`), not in the order requests arrived. An earlier page, or the search engine that linked to the current page, is never shown as loaded by it.
- A page's own subdomains are merged into its card (one card per site). Hosts on other domains get their own card.
- The streamer draws the image from its own request log, not from a screenshot, so it shows the current log (`session.network_log_max_entries`, default 1000) even while the tab is loading or blank.

```bash
# Light theme, every host and group expanded, 3x resolution
curl -s "http://localhost:8080/api/sessions/$ID/graph.png?theme=light&expand=all&scale=3" \
  -H "X-Session-Token: $TOKEN" -o graph.png

# Only failed scripts and stylesheets, top to bottom
curl -s "http://localhost:8080/api/sessions/$ID/graph.png?failed=1&type=script,stylesheet&direction=vertical" \
  -H "X-Session-Token: $TOKEN" -o failures.png
```

The response is `Content-Type: image/png` with `Cache-Control: no-store` and a `Content-Length`, so a live graph is never cached and a partial image is reported as an error.

| Response | When |
| :--- | :--- |
| `400 invalid_graph_options` | An unknown or out-of-range option. The message gives the reason, for example `theme must be dark or light`. |
| `409 container_not_ready` | The container is still starting. |
| `404` | The session has ended. |
| `429 graph_render_busy` | Two images are already being drawn for this session. Includes `Retry-After`. |
| `502 graph_render_failed` | Drawing failed, or the image is larger than 32 MiB. |
| `504 graph_render_timeout` | Drawing took longer than 45 seconds. |

A graph larger than `width`×`height` at the requested `scale` is shrunk to fit. Images are limited to 8192 pixels per side and 24 megapixels.

| Parameter | Values | Default | Meaning |
| :--- | :--- | :--- | :--- |
| `theme` | `dark`, `light` | `dark` | Colour scheme. |
| `direction` | `horizontal`, `vertical` | `horizontal` | Direction the graph flows. |
| `expand` | `origin`, `all`, `collapsed` | `origin` | `origin` shows the resource types of the opened host, `all` opens every group down to its files, `collapsed` shows hosts only. |
| `type` | comma list of `document`, `script`, `stylesheet`, `image`, `font`, `xhr`, `media`, `other` | all | Only these resource types. |
| `failed` | `0`, `1` | `0` | Only failed requests. |
| `scale` | `1`–`4` | `2` | Pixel scale (1 = layout size). |
| `width`, `height` | 320–8000 | `1400`, `900` | Size the image is fitted into (in layout units, multiplied by `scale`), and where long rows wrap. |
| `origin` | hostname | the opened page | Start the graph from another host. |
| `caption` | `0`, `1` | `1` | Add a caption line (origin, counts, theme, UTC time). |

MCP clients get the same image from the `resource_graph` tool ([Automation → tools](automation.md#tools)).

## Resource capture

When `capture.enabled` is on (see [Configuration](configuration.md#capture)), the viewer's **Record** option saves every response body the sandbox downloads and keeps the archive after the session ends.

- A session can be recorded once. The archive id is the session id.
- Starting again while recording returns the same archive and key (`200`).
- Starting again after stopping returns `409 archive_exists`.
- Before recording starts, `GET /api/sessions/{id}/capture` returns `200` with `recording:false` and zero counts.
- While recording, the owner's status response also includes `archive_key`, so a viewer that joined partway through can open the files after stopping. The key is never saved and is gone once recording ends.

```bash
# Start. Save the archive key; it is not shown again.
curl -s -X POST "http://localhost:8080/api/sessions/$ID/capture/start" \
  -H "X-Session-Token: $TOKEN"
# -> {"archive_id":"<session id>","archive_key":"<64 hex>","started_at":"..."}

# Progress
curl -s "http://localhost:8080/api/sessions/$ID/capture" \
  -H "X-Session-Token: $TOKEN"

# Stop and copy the remaining files
curl -s -X POST "http://localhost:8080/api/sessions/$ID/capture/stop" \
  -H "X-Session-Token: $TOKEN"
# -> {"items":84,"bytes":3128442,"deduped":12,"complete":true}

# After the session has ended, the archive key is the only credential
curl -s "http://localhost:8080/api/captures/$ID" -H "Authorization: Bearer $KEY"
curl -s -OJ "http://localhost:8080/api/captures/$ID/blobs/$SHA256" \
  -H "Authorization: Bearer $KEY"
curl -s -o "$ID.zip" "http://localhost:8080/api/captures/$ID/download" \
  -H "Authorization: Bearer $KEY"
```

`meta.json` records the session, the start URL, `created_at`/`ended_at`, `complete`, counts and sizes, and one row per request with:

- `url`, `final_url`, `method`, `status`, `mime`, `type`
- `size_wire`, `size_decoded`, `sha256`, `sha1`
- `file` (path in the archive) and `filename`
- `tab`, `origin_host`
- `ts_requested`, `ts_finished`, `ts_saved`
- cache and service-worker flags
- `state`: `captured`, `too_large`, `excluded_type`, `missing_body` or `failed`

Only rows with `state: captured` have a stored file. The same URL can appear more than once with different `sha256` values. Identical bodies are stored once.

Files are stored in a folder tree that mirrors the URLs, under `$ISOLA_DATA_DIR/captures/<archive_id>/files/<host>/<path>…`, with `meta.json` and `index.txt`. Each `index.txt` line is `url<TAB>file<TAB>status<TAB>mime<TAB>size<TAB>sha256[:12]`; repeated identical requests share one line ending in `xN`. `filename` is always the last part of `file`.

`GET /api/captures/{id}/files/{path...}` serves a file by its path, and `/blobs/{sha256}` by its hash. Both send `Content-Disposition: attachment` and `X-Content-Type-Options: nosniff`, because a captured page may be hostile and must never be shown on the isola origin. The viewer only previews text and images, and shows HTML as source.

Some traffic cannot be recorded: Chromium memory-cache hits, `blob:` and `data:` content, `Media` responses, WebSocket and SSE frames, POST bodies, and worker and out-of-process iframe traffic. HLS video segments loaded by `hls.js` arrive as XHR and are recorded one by one. If a session ends before the last copy (for example because the container crashed), the rows copied so far are kept and the archive is marked incomplete.

## Shares

Create a view-only link, list links and revoke one:

```bash
curl -s -X POST http://localhost:8080/api/sessions/$ID/shares \
  -H "X-Session-Token: $TOKEN"
# -> {"token":"...","share_url":"http://localhost:8080/share/<token>"}

curl -s http://localhost:8080/api/sessions/$ID/shares -H "X-Session-Token: $TOKEN"
curl -s -X DELETE http://localhost:8080/api/sessions/$ID/shares/<token> \
  -H "X-Session-Token: $TOKEN"
```

A share token is view-only. It can open the video stream but cannot send input or control the session; those requests return `403`.

A share link lasts as long as its session, and extending the session extends its links. `DELETE` returns `404` (`share_invalid`) for a link that belongs to another session.

## Handover

A handover lends an agent's browser to a person for one step, such as a captcha or a sign-in. Only the MCP tool [`request_human`](automation.md#handing-the-browser-to-a-person) starts one. The person's page at `/handover/<token>` makes up a random key of 32 lowercase hex characters, stores it, and sends it as `X-Handover-Key` with every call. The first key to arrive owns the link:

```bash
KEY=$(openssl rand -hex 16)
curl -s -X POST http://localhost:8080/api/handover/<token>/claim -H "X-Handover-Key: $KEY"
# -> {"id":"...","instruction":"Solve the captcha","check":true,"status":"waiting","rev":1,
#     "agent_stalled":false,"allowed_sites":null,"expires_at":"...","version":"1-waiting-false"}

curl -s "http://localhost:8080/api/handover/<token>?version=1-waiting-false" -H "X-Handover-Key: $KEY"

curl -s -X POST http://localhost:8080/api/handover/<token> -H "X-Handover-Key: $KEY" \
  -H "Content-Type: application/json" -d '{"status":"done"}'
```

- `GET` with the last `version` answers when something changed, or after 20 seconds. `rev` goes up with each request the agent makes behind the same link.
- `agent_stalled` is true when the step is finished but the agent has not been seen for a minute.
- The key opens the WebSocket (as `handover_token`) while `status` is `waiting`, and nothing else: it cannot extend, share or delete the session.
- `409 handover_claimed` means another browser owns the link. `404 handover_closed` means the agent gave out a newer link, or the step was already answered. `410` means the session is gone.

## Invited agent

The owner of a session can let an AI agent in through MCP; **Invite an agent** in the viewer's **⋮** menu uses these calls. See [Inviting an agent into your session](automation.md#inviting-an-agent-into-your-session) for what the agent may do. All of them need `X-Session-Token`.

```bash
curl -s -X POST http://localhost:8080/api/sessions/<id>/agent/invite -H "X-Session-Token: <token>" \
  -H "Content-Type: application/json" -d '{"act":false}'
# -> {"code":"K7QM-42XD","expires_at":"..."}
```

- A code works once and for 5 minutes. A new one replaces it. `409 mcp_disabled` means that MCP is off, `409 agent_connected` that an agent is already in the session.
- `GET /agent` returns `state` (`none`, `invited` or `connected`), `act`, `paused`, and when they apply `ask` (why it wants control), `help` (what it asks the person to do), `last_tool`, `last_tool_at` and `invite_expires_at`. `last_tool` is `waiting` while the agent waits for the person to stop using the page.
- `PATCH /agent` takes `paused`, `act`, or both. Setting `act` also answers an open `ask`. `404 no_agent` means that no agent is connected.
- `POST /agent/help` takes `{"status":"done"}` or `{"status":"failed"}`.

## Errors

Errors always have this shape:

```json
{ "error": { "code": "invalid_resolution", "message": "resolution exceeds maximum" } }
```

## WebSocket

One endpoint, `/ws/{sessionId}`, carries all of a session's live traffic. Query parameters choose the channel:

| Parameter | Values | Purpose |
| :--- | :--- | :--- |
| `channel` | `isola` (default) or `input` | `isola` carries video and state; `input` carries JSON input. |
| `host` | `1` | Marks the connection as the host, which is allowed to send input. |
| `session_token` | owner token | Full control. |
| `share_token` | share token | View only; input and control are refused. |
| `handover_token` | the key that claimed a handover link | Control of the browser until the handover is finished or replaced; the relay then closes the connection. |
| `admin_token` | admin token | Administrative access. |

```
ws://localhost:8080/ws/<SESSION_ID>?channel=isola&session_token=<TOKEN>
ws://localhost:8080/ws/<SESSION_ID>?channel=input&host=1&session_token=<TOKEN>
```

Video and audio arrive on the `channel=isola` socket as H.264 and Opus frames. Input sent on the `channel=input` socket is isola JSON, which the relay passes to the container and applies to the page. The binary packet format and `stream_init` are described in [Transport](transport.md). To build your own viewer or controller, see [Session WebSocket](automation.md#session-websocket-custom-clients).

The relay connects to the container before it accepts the client's connection. If the streamer cannot be reached, the client gets HTTP `502` and no socket is opened. If Docker then confirms the container is gone, the session is ended right away instead of at the next health check. Retry a failed connection like any other disconnect, with increasing delays and never in a tight loop. Stop once `GET /api/sessions/{id}` reports `terminated` or `error`; an ended session still returns `200` with its details until it is cleaned up.

The relay limits message sizes and write times so neither side can block it:

- 12 MiB per message from the client
- 32 MiB per message from the container, and 1 MiB per text (control) message from the container
- 30 seconds to write each message
- 90 seconds to read from the container

A client that sends a message over the limit, or stops accepting messages for 30 seconds, is disconnected. The relay closes both sockets together. Idle viewers are fine: there is no read timeout for clients, and a ping every 30 seconds keeps the connection alive. See [Transport → Relay lifecycle and limits](transport.md#relay-lifecycle-and-limits).
