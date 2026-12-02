---
name: isola-mcp-usage
description: "How to drive isola over MCP: endpoint and handshake, the full tool catalog with exact arguments, recipes for browsing/inspection/evidence, and the REST route map when MCP is unavailable."
---

# Driving isola over MCP

isola runs throwaway browser sandboxes. `POST /mcp` (Streamable HTTP) has a
fixed set of tools that start a Chromium container, navigate, read and click,
show everything the page loaded, and delete the container when you close it.
Everything the viewer's Analysis panel shows is available as a tool, so a script
sees the same data as a person.

Use it to: load a page you can't fetch directly, take screenshots as proof,
click through a flow, and collect network and OSINT evidence (hosts, headers,
TLS, redirects, trackers, DNS, robots/security.txt, request graphs). For plain
HTML, a normal HTTP client is cheaper.

## 1. Connect

Endpoint: `http://<host>:8080/mcp`, on the same origin as the UI and API. There
is no separate SSE URL.

Auth: every request needs `Authorization: Bearer <mcp token>`. MCP is off by
default. On the server it is turned on with `mcp.enabled` and `mcp.token` (env
`ISOLA_MCP_ENABLED`, `ISOLA_MCP_TOKEN`; tokens must be at least 32 characters or
the server will not start). MCP off → 404. Missing or wrong token → 401.
`ISOLA_API_TOKEN` does not apply to MCP calls.

Client config (Cursor, other IDEs and SDKs handle the handshake for you):

```json
{ "mcpServers": { "isola": { "url": "http://localhost:8080/mcp",
  "headers": { "Authorization": "Bearer ${env:ISOLA_MCP_TOKEN}" } } } }
```

Calling it over plain HTTP, three rules:

1. The endpoint keeps state. The first request is `initialize`. Take
   `Mcp-Session-Id` from its response headers and send it on every later request.
2. Send `Content-Type: application/json` (without it the server returns `415`)
   and `Accept: application/json, text/event-stream`. SDK clients send `Accept`;
   the server also works without it.
3. Responses are SSE: read the `data: {...}` line. A notification (a message
   without an `id`, such as `notifications/initialized`) returns `202` with an
   empty body.

```bash
TOKEN=...; H=(-H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream")
curl -si -X POST localhost:8080/mcp "${H[@]}" -d '{"jsonrpc":"2.0","id":1,"method":"initialize",
  "params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"cli","version":"1"}}}'
# -> Mcp-Session-Id: <sid>
curl -s -o /dev/null -X POST localhost:8080/mcp "${H[@]}" -H "Mcp-Session-Id: $SID" \
  -d '{"jsonrpc":"2.0","method":"notifications/initialized"}'
curl -s -X POST localhost:8080/mcp "${H[@]}" -H "Mcp-Session-Id: $SID" \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call",
       "params":{"name":"create_session","arguments":{"url":"https://example.com"}}}'
```

`tools/list` returns every tool's argument schema; read it instead of
hard-coding arguments. Tool results are JSON text, except `click` and `type`
("ok") and `close_session` ("terminated"). A failing tool returns `isError`
with a message saying what went wrong (bad ref, session gone, result too large).

## 2. The loop that always works

`create_session` → `inspect_session`/`snapshot` → act (`click`/`type`/
`navigate`) → `get_network`/`get_headers`/… → `close_session`.

Each session has a UUID, and tools only need `session_id` (the server
remembers who owns it). Calling a tool on a missing or stopped session fails
with "session not found" or "session is not running".

## 3. Tools

### Session lifecycle

| Tool | Arguments | Returns |
|---|---|---|
| `create_session` | `url`; `tor` (false), `tor_country` ("se" or "se,no", requires `tor`), `wait_ready` (true), `wait_document` (true) | `session_id`, `url`, `tor_enabled`, `tor_country`, `automation_ready`, `document_seen`, `inspect` |
| `navigate` | `session_id`, `url`; `wait_document` (true) | `inspect` + `document_seen`; retries while the control socket is still connecting (503) |
| `close_session` | `session_id` | `terminated`; deletes the container |

- By default `create_session` waits until CDP is connected and the main page
  has loaded. If the session never becomes usable, it ends the session and
  returns the error, so a failed launch does not leave a container running.
- `tor: true` waits until Tor is connected, and the browser then has no direct
  internet access. It uses a warm Tor container when the pool has one for the
  same exit country (`warm_pool.tor_size`); otherwise it starts cold.
  `tor_country` is strict: if no exit in that country is reachable, the launch
  fails instead of using another country.
- Always call `close_session`. If your client crashes, the session still expires
  when its time runs out, but the container uses resources until then.

### Reading the page

| Tool | Arguments | Returns |
|---|---|---|
| `inspect_session` | `session_id` | short `{page_title, nodes, network:{entry_count, documents:[{url,status,method}]}}`, plus `posture:{score,total,grade}` (newest page) and `trackers:{third_party_hosts,beacons,trackers}` when the streamer supports them |
| `snapshot` | `session_id` | accessibility tree nodes `{ref, role, name, x, y, w, h}` (position and size may be 0) |
| `get_links` | `session_id`; `limit` (200, max 1000), `host_contains` (matches the link URL) | `{url, title, count, links:[{href, text, ref}]}`. `href` is absolute; `ref` is included when the link can be matched to a snapshot node |
| `screenshot` | `session_id`; `format` `png` (default) or `jpeg`, `quality` 1–100 (85) | image block + `{format, mime, width, height, bytes}` |

- `snapshot` is for automation; `screenshot` is what a person would see. Use
  `screenshot` for CAPTCHAs, layout and pages drawn on a canvas. Use `snapshot`
  to pick what to click.
- Every `snapshot` renumbers the `ref` values. After `navigate`, or a click that
  loads a new page, call `snapshot` again before the next `click` or `type`.
- Use `get_links` to move around a site: `click` its `ref` or `navigate` to its
  `href`.

### Acting

| Tool | Arguments |
|---|---|
| `click` | `session_id`, `ref` (from the latest snapshot) |
| `type` | `session_id`, `text`; optional `ref` to focus first |

- `type` only inserts text (`Input.insertText`). It cannot press keys or Enter.
  To submit a form, call `snapshot` after typing and `click` the submit button's
  `ref`.
- `click` and `type` both click the centre of the element from the
  accessibility tree. If an element's position is 0,0 (some pages have no layout
  data there), the click lands in the wrong place. Check with `screenshot`, and
  prefer `navigate` or `get_links`.

### Session data (cookies, headers, storage)

| Tool | Arguments | Returns |
|---|---|---|
| `set_session_data` | `session_id`, plus any of: `cookies` (`name`, `value`, and optional `domain` or `url`, `path`, `secure`, `http_only`, `same_site` = `strict`/`lax`/`none`, `expires` in Unix seconds), `headers` (`name`, `value`, optional `domains` list matched as suffixes), `local_storage` / `session_storage` (string maps for the page's current origin), `reload` (false) | `{status, cookies, headers, storage, reloaded}` with counts only |

- A cookie without `domain` or `url` is set for the session's starting host,
  so `{"cookies":[{"name":"sid","value":"abc"}]}` is enough after
  `create_session`.
- Cookies are domain cookies. They apply to the domain and its subdomains, in
  every tab, and stay across page loads. Names starting with `__Host-` or
  `__Secure-` are rejected (`400`), because Chromium would silently refuse them
  on a domain cookie.
- Headers are set per tab (`Network.setExtraHTTPHeaders`), and a second call
  replaces the earlier set. A tab opened later starts without them. `domains`
  only checks the page's current host; the headers are still sent with every
  request the tab makes, including to other sites. They are lost when the
  viewer's input connection reconnects (for example after switching tabs); call
  it again to restore them. Duplicate header names are rejected.
- `local_storage` and `session_storage` need the page to already be on that
  origin. On `about:blank` or another origin the tool fails
  (`409 seed_origin_mismatch` in the REST API), so `navigate` first. Session
  storage is set again on each new page load by a script.
- `reload: true` loses the page's current state, but a single-page app that
  already started without a cookie often needs it.
- Same limits and rules as `POST /api/sessions/{id}/seed`
  ([API → Send custom data](../../api.md#send-custom-data-to-the-page)):
  50 cookies, 20 headers, 10 storage origins, 64 KiB, 4096 bytes per value.
  `same_site: "none"` needs `secure: true`. Values are never logged.

The viewer has the same feature under **Session actions → Custom data…**. Only
the owner can use it; a view-only share link has no session token.

### Network and evidence

These tools read the same data as the viewer's Network panel, without the
shortening the UI does. The log holds the most recent
`session.network_log_max_entries` requests (default 1000). `get_network` is also
available as `GET /api/sessions/{id}/network`, with the same data and the same
`type`, `host_contains`, `url_contains` and `limit` filters. Use that when MCP is
off or a plain HTTP client is simpler (see section 5).

| Tool | Arguments | What it gives you |
|---|---|---|
| `get_network` | `session_id`; `type` (e.g. `Document`, `Script`), `host_contains` (hostname substring only), `url_contains` (anywhere in URL), `limit` | every captured request: `url`, `method`, `status`, `type`, `ip`, `protocol`, `connection_id`, `bytes`, `sha1`, `failed`, `error`, `tab`, `origin_host`, `headers`, `tls`, `redirects`, `posture`, `third_party`, `tracker` |
| `get_headers` | `session_id`; `host_contains`, `url_contains`, `type`, `documents_only` (true), `limit` (50), `include_tls` (true) | response headers + TLS cert summary per request |
| `get_posture` | `session_id`; `host` (text to match in the URL) | security-header check per page: HSTS, CSP, frame protection, nosniff, Referrer-Policy, Permissions-Policy, COOP/COEP, 0–7 score, A–F grade. `tls_state` and `note` describe the connection; an untrusted or plain-HTTP connection caps the grade at C |
| `get_redirects` | `session_id`; `host_contains`, `url_contains`, `documents_only` (true), `limit` (20) | redirect chains with each hop's status |
| `get_trackers` | `session_id`; `third_party_only`, `include_beacons` (true), `include_cookies` (true), `limit` (100) | per-host counts/bytes, known tracker families, beacon count, cookie-family fingerprints |
| `host_intel` | `session_id`; `host` (leave out to use the most recent page's host), `include_cname` (true) | passive DNS: IPs, PTR, ASN, organisation, country, CNAME chain. Contacts no outside service and never the target |
| `probe_host` | `session_id`; `host` (leave out to use the page's host), `checks` `robots`,`securitytxt`,`sitemap`,`wellknown`,`favicon` (default: the first three) | active recon from inside the sandbox, one limited request per check. `favicon` returns mmh3 and SHA-1 hashes. Requires `intel.enabled` (`ISOLA_INTEL_ENABLED`) |
| `resource_graph` | `session_id`; `theme` `dark`/`light`, `direction` `horizontal`/`vertical`, `expand` `origin`/`all`/`collapsed`, `types` comma list (`document,script,stylesheet,image,font,xhr,media,other`), `failed_only`, `scale` 1–4 (2) | PNG of start → pages (in visit order) → hosts → resource types → files, plus a text block with details |

Common mistakes:

- On `get_network`, `get_headers` and `get_redirects`, `host_contains` only
  matches the hostname. A path, query or scheme matches nothing there; use
  `url_contains` for those. `get_links` is the exception.
- Filters remove entries, not fields. An entry from a filtered `get_network`
  call is still complete, so `headers`, `tls`, `posture` and `connection_id`
  are all there.
- `get_network` and `resource_graph` refuse results over 8 MiB with an error
  saying how to narrow them, and `resource_graph` also times out after 45
  seconds. Retry with `limit`, `expand=collapsed`, `types=` or `scale=1`.
  Results are never silently cut off.
- Requests between hosts do not show cause and effect. `origin_host` is the
  host of the main page that loaded an entry (iframes count as their parent
  page), and pages are listed in visit order. Do not claim "page X loaded host
  Y" beyond what those fields say.

## 4. Recipes

**Triage an unknown page**

```
create_session {url}
inspect_session {}
get_links {limit: 40}
get_network {type: "Document", limit: 10}      # did it load, and with what status?
screenshot {format: "jpeg", quality: 70}       # confirm what actually rendered
close_session {}
```

**Who is behind it, and is it suspicious**

```
get_network {limit: 200}                    # third_party, tracker, connection_id, ip
get_trackers {third_party_only: true}
get_redirects {documents_only: true}
host_intel {}                               # most recent document host
get_posture {}                              # header grade + TLS verdict
probe_host {checks: "robots,securitytxt,sitemap"}
```

**Evidence for a report**

`resource_graph {theme: "light", expand: "origin"}` for the request graph,
`screenshot` for what the page looked like, and `get_network` entries you can
quote exactly (`ip`, `sha1`, `status`, `origin_host`).

**Click through a flow**

`snapshot` → `click {ref}` → `snapshot` (a new page has new refs) →
`type {ref, text}` → `snapshot` → `click` the submit button's ref →
`get_network` to see what the page sent.

**Open a page as a logged-in user**

```
create_session {url: "https://app.example.com"}
set_session_data {cookies: [{name: "sid", value: "<token>"}], reload: true}
# or per-origin storage, after the page has loaded:
set_session_data {local_storage: {"auth": "<jwt>"}, reload: true}
```

A cookie without `domain` is set for the session's starting host. Storage
needs the page to already be on that origin. `reload: true` restarts the app
with the new values.

**Research through Tor, from a chosen country**

`create_session {url, tor: true, tor_country: "se"}`. It is slower to start. If
it cannot connect through that country, the launch fails; it never falls back
to a direct connection.

## 5. REST routes (when MCP is not enabled)

Same origin, JSON, under `/api`. `GET /api/openapi.json` lists every field.

| Method | Path | Auth |
|---|---|---|
| `GET` | `/api/config` | none: feature flags, resolutions, `create_auth_required`, `max_sessions`, `intel_enabled` |
| `POST` | `/api/sessions` | optional bearer (`ISOLA_API_TOKEN`) |
| `GET`/`PATCH`/`DELETE` | `/api/sessions/{id}` | `X-Session-Token`: details / extend / end |
| `POST` | `/api/sessions/{id}/resize` | `X-Session-Token`: change resolution |
| `POST` | `/api/sessions/{id}/audio` | `X-Session-Token`: audio on or off |
| `POST` | `/api/sessions/{id}/seed` | `X-Session-Token`: send cookies, headers and storage to the page; owner only |
| `GET` | `/api/sessions/{id}/network` | `X-Session-Token`: the full network log; `type`, `host_contains` (hostname), `url_contains` (full URL), `limit` (1–1000). Same data, filters and 8 MiB limit as MCP `get_network` |
| `GET` | `/api/sessions/{id}/graph.png` | `X-Session-Token`: request graph PNG |
| `GET` | `/api/sessions/{id}/intel` | `X-Session-Token`: passive DNS and active probes |
| `POST`/`GET`/`DELETE` | `/api/sessions/{id}/shares[/{token}]` | `X-Session-Token`: view-only share links |
| `GET` | `/api/share/{token}` | none |
| `WS` | `/ws/{sessionId}` | `session_token` query (handshake only) |

`POST /api/sessions` returns `id` and `session_token`; keep the token for every
later call. `429 max_sessions_reached` means the instance has reached its limit
(`ISOLA_MAX_SESSIONS`); wait for the `Retry-After` time. Never put
`session_token` in an HTTP URL; only the WebSocket connection accepts it as a
query parameter. There is no raw CDP or BiDi access (`cdp_url` points to isola's
input channel, not DevTools).

The network log without MCP, with the same entries and filters as `get_network`:

```bash
ID=...; TOKEN=...
curl -s "http://localhost:8080/api/sessions/$ID/network?type=Document&limit=5" \
  -H "X-Session-Token: $TOKEN"
# -> {"count":1,"entries":[{url, method, status, type, mime, bytes, ip,
#     origin_host, headers, tls:{security_state}, redirects, posture, ...}]}
```

Without filters, the streamer's response is returned unchanged. With any
filter, the response is `entries` and `count`, and each entry keeps all its
fields. Invalid values (`limit=0`, a `host_contains` over 253 bytes) return
`400 invalid_network_query` instead of being ignored. A log over 8 MiB returns
`502 network_failed`, never a cut-off `200`. `host_contains` only matches the
hostname here too; put a path in `url_contains`.
