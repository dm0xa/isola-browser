# Automation

There are three ways to automate isola:

- **REST API**, for scripts and CI: sessions, the network log (`GET /api/sessions/{id}/network`), recon, the request-graph PNG, custom data and archives. See the [API reference](api.md).
- **MCP (Model Context Protocol)**, for AI agents. A small, fixed set of tools controls sandboxed sessions. This is the easiest way to let an assistant browse.
- **The session WebSocket**, for your own viewer or controller that sends input and receives the stream directly.

Raw CDP and WebDriver BiDi are not available to outside clients. The streamer uses CDP inside the session container to control Chromium, but the API has no CDP or BiDi passthrough. For scripted control, use the [REST API](api.md) and MCP. The create-session response still has a `cdp_url` field for compatibility; it points to the input channel described below, not to raw CDP.

## MCP (Model Context Protocol)

The backend serves MCP over Streamable HTTP at `POST /mcp`, on the same port as the UI and API. Turn it on and set a token in [`backend/config.yaml`](../backend/config.yaml):

```yaml
mcp:
  enabled: true
  token:
    - "<openssl rand -hex 32>"
    - "<another>"
```

Or with environment variables: `ISOLA_MCP_ENABLED=true` and `ISOLA_MCP_TOKEN=...` (`MCP_ENABLED` and `MCP_TOKEN` also work; separate several tokens with commas). Each token must be at least 32 characters, or the backend will not start. Generate one with `openssl rand -hex 32`. Any of the configured tokens is accepted.

`ISOLA_API_TOKEN` is separate. It protects `POST /api/sessions` for REST clients. MCP `create_session` does not need it, because the MCP token has already been checked and the tool calls the handler directly.

After changing MCP settings, restart the `isola` service (`docker compose up -d --force-recreate isola`) and reload MCP in your client (for example Cursor).

Every request must send `Authorization: Bearer <token>`. The server remembers which session belongs to which MCP client, so tools only need a `session_id`.

### Tools

| Tool              | Purpose                                                                                                                                |
| ----------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
| `create_session`  | Start a sandbox at `url`. Optional `tor` sends all traffic through Tor, and `tor_country` picks exit countries. `mode=restricted` checks certificates and accepts `allowed_sites`. By default waits until CDP is connected and the main page has loaded. Returns `session_id`, `inspect` and `document_seen`. |
| `navigate`        | Go to a URL, retrying while the control socket starts. Returns `inspect` and `document_seen` when `wait_document` is true (the default). A page that fails to load gives `status: "failed"` and the reason in `load_error`. |
| `inspect_session` | Short summary: page title, number of snapshot nodes, HTTP status of each page.                                                          |
| `set_session_data`| Send cookies (the domain defaults to the session's starting host), extra request headers, and localStorage/sessionStorage for the current origin to the page. Optional `reload`. |
| `snapshot`        | The page's elements, one compact line each (`e12 link "Docs"`), with `ref` values to use in `click`, `type`, `press_key` and `scroll`. Options: `interactive_only`, `contains`, `limit` (150, max 1000), `offset`, `format` (`text` or `json`). |
| `read_page`       | The page's visible text with headings, lists and tables. Reads the main content when the page marks it (`whole_page` for everything). `find` returns only the passages around a phrase. Long pages come in parts (`offset`, `limit`). |
| `screenshot`      | Image of the page, taken through CDP. Returns the image plus a text block with `format`, `mime`, `width`, `height` and `bytes`. `format` is png or jpeg, with optional `quality` for jpeg. `full_page` captures the whole page in up to 5 images. |
| `click`           | Scroll the element `ref` into view and click it, or click the point `x`, `y`. Fails without clicking if something covers the element. Answers with the page's url and title and [what changed](#what-an-action-reports). |
| `hover`           | Move the pointer over a `ref` or a point without clicking. Answers like `click`. |
| `fill_form`       | Set several fields in one call. Answers with what each field holds now, or why it could not be set. Does not submit. |
| `type`            | Type text. With `ref`, replaces that field's content (`append: true` adds to it); without, inserts at the cursor. Answers with the field's new value, or only the length for a password. Text is typed with key events, so date pickers and search suggestions react to it; line breaks, tabs and text over 200 characters are inserted and followed by the `End` key. Does not submit; follow with `press_key Enter`. |
| `press_key`       | Press a key or chord (`Enter`, `Tab`, `Escape`, `ArrowDown`, `PageDown`, `ctrl+a`, `shift+Tab`). Optional `ref` is clicked first. An unknown key is an error. `click` and `press_key` take `accept_dialog` (and `prompt_text`) to answer OK to a `confirm` or `prompt` they raise. |
| `scroll`          | Scroll the page, or the element `ref`, by `direction` (`down` default, `up`, `left`, `right`) and `amount` (600 pixels).                |
| `wait_for`        | Wait until `text` appears, `text_gone` disappears and/or no new request starts for `network_idle_ms`. `timeout_ms` defaults to 10000 (max 60000). |
| `history`         | `back`, `forward` or `reload` in the active tab. Answers with the new url and title.                                                    |
| `tabs`            | List the browser tabs (`*` marks the active one), or `new`, `switch` and `close` one by `id`.                                          |
| `get_network`     | The network log, with optional filters `type`, `host_contains` (text in the hostname), `url_contains` (text anywhere in the URL) and `limit`. Entries include headers, TLS, redirect chains, first/third-party flags and tracker labels, with or without filters. A log over 8 MiB is refused with an error that says how to narrow it. |
| `get_headers`     | Response headers (and TLS) per request, pages only by default. Filters: `host_contains` (hostname), `url_contains`, `type`, `limit`, `include_tls`. |
| `get_posture`     | Security-header check per page: HSTS, CSP, frame protection, nosniff, Referrer-Policy, Permissions-Policy, COOP/COEP, with a 0–7 score and an A–F grade. `tls_state` and `note` describe the connection; an untrusted or plain-HTTP connection caps the grade at C. |
| `get_redirects`   | Redirect chains, with the status code of each step. Filters: `host_contains` (hostname), `url_contains`, `documents_only`, `limit`. |
| `get_trackers`    | Third parties and trackers: request count and bytes per host, known tracker families, beacons and cookie fingerprints. Options: `third_party_only`, `include_beacons`, `include_cookies`, `limit`. |
| `host_intel`      | Passive DNS lookup for a host: IPs, PTR, ASN, organisation, country and the CNAME chain. Leave out `host` to use the host of the most recent page. |
| `probe_host`      | Active recon from the sandbox, one limited request per check: `robots`, `securitytxt`, `sitemap`, `wellknown`, `favicon` (mmh3 and SHA-1). Runs the first three by default. Every check requests the host itself; no outside service is contacted. `host` is optional (defaults to the current page's host), and `checks` takes a comma list or `all`. Requires `intel.enabled` (`ISOLA_INTEL_ENABLED`). |
| `resource_graph`  | Draw the requests as a PNG graph (hosts → resource types → files). Options: `theme`, `direction`, `expand`, `types`, `failed_only`, `scale` (1–4). Returns the image and a text block with details. Limited to 45 seconds and 8 MiB. |
| `get_links`       | Links on the current page (`href` and text, plus the page URL and title). Optional `limit` and `host_contains`. A link includes a snapshot `ref` when it can be matched, so you can either `click` it or `navigate` to it. |
| `request_human`   | Ask a person to do one step in the browser, such as solving a captcha or signing in. Returns a link for them, unless they still have the page open. See [Handing the browser to a person](#handing-the-browser-to-a-person). |
| `wait_for_human`  | Wait until the person finishes that step, answers `request_control`, or ends a pause. |
| `session_time`    | Minutes left before the session closes. `extend` adds time, up to the server's maximum. |
| `attach_session`  | Join a session a person has open, with the `invite` code they gave you. See [Inviting an agent into your session](#inviting-an-agent-into-your-session). An MCP token reaches only sessions it created or was invited to. |
| `request_control` | In a session joined with look only: ask the person to let you click, type and open pages. |
| `close_session`   | End the session and delete the container.                                                                                              |

### Tool arguments

| Tool             | Notable arguments                                                                                                                                                 |
| ---------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `create_session` | `url`. `tor` (default false) sends the session through Tor; the browser has no direct internet access then, so startup waits until Tor is connected. `tor_country` (for example `se` or `se,no`) limits Tor exits to those countries (two-letter ISO 3166-1 codes) and requires `tor`. `mode`: `hostile` (default) or `restricted`, and `allowed_sites` (requires `restricted`), as in [Restricted mode](api.md#restricted-mode). Agents are told to leave `mode` out unless the person asks for `restricted` or the task needs a person to sign in or pay, a named secret or `allowed_sites`. With `allowed_sites`, `navigate` and `tabs new` refuse other sites with an error, and a click that leads to one reports it as blocked. `wait_ready` (default true). `wait_document` (default true). Returns `session_id`, `tor_enabled`, `tor_country` (the countries in use), `automation_ready`, `document_seen`, and `inspect` when the checks pass. If the session never becomes usable, the tool ends it and returns the error, so a failed launch does not leave a container running. |
| `navigate`       | `session_id`, `url`, `wait_document` (default true). Retries while the control socket is not ready (HTTP 503).                                                    |
| `set_session_data` | `session_id`, plus any of: `cookies` (`name`, `value`, and optional `domain`, `path`, `secure`, `http_only`, `same_site`, `expires`), `headers` (`name`, `value`, optional `domains`), `local_storage` (string map, current origin), `session_storage` (string map, current origin), `reload` (default false). Returns how many of each were applied. Same rules as [`POST /api/sessions/{id}/seed`](api.md#send-custom-data-to-the-page), except storage always uses the page's current origin (there is no `origin` argument). |
| `get_network`    | `type` (e.g. `Document`), `host_contains` (hostname), `url_contains` (full URL), `limit`.                                                                          |
| `get_redirects`  | `host_contains` (hostname), `url_contains` (full URL), `documents_only`, `limit`.                                                                                  |
| `resource_graph` | `theme`: `dark` (default) or `light`. `direction`: `horizontal` or `vertical`. `expand`: `origin` (default), `all` or `collapsed`. `types`: comma list of `document`, `script`, `stylesheet`, `image`, `font`, `xhr`, `media`, `other`. `failed_only`. `scale`: 1–4 (default 2). Returns the PNG and a text block with `format`, `bytes`, `theme`, `width` and `height`. Invalid values are rejected before drawing. The call times out after 45 seconds and refuses a PNG over 8 MiB; if that happens, retry with `scale=1` or `expand=collapsed`. |
| `get_links`      | `limit` (default 200, max 1000), `host_contains`. Returns `{url, title, count, links:[{href, text, ref}]}` with absolute `href` values. `ref` is included when the link matches a snapshot node (the snapshot is refreshed automatically), so you can `click` the `ref` or `navigate` to the `href`. |
| `screenshot`     | `format`: `png` or `jpeg`. `quality`: 1–100 for JPEG (default 85). Returns the image plus a text block with `format`, `mime`, `width`, `height` and `bytes`. The image data is not repeated in the text. `full_page` (default false) captures the whole page instead of the visible part, as JPEG unless `format` says otherwise, and `offset` starts that many pixels from the top. Pictures wider than 1280 pixels are shrunk to that width, because a larger picture costs an agent more tokens; `full_size` (default false) keeps the real size; see [below](#snapshot-screenshot-and-graph). |
| `read_page`      | `find`, `whole_page` (default false), `offset`, `limit` (characters, default 8000, max 40000). Text hidden with CSS and frames from other sites are left out. |
| `fill_form`      | `fields`: a list of `{ref, value}`, at most 50, set in order. `value` is the text, an option's label for a select, `true` or `false` for a checkbox, switch or radio button, `YYYY-MM-DD` for a date, `HH:MM` for a time. An empty value clears a text field. A field that fails does not stop the others. |
| `request_human`  | `instruction`: what the person should do, at most 500 characters. `kind`: `check` for a captcha or another test for humans; leave it out for sign-ins, payments and approvals. |
| `wait_for_human` | `timeout_ms` (default 50000, max 120000). Answers `still waiting` when the time is up, and says whether the person has opened the link, is working on it, or left; call it again. |
| `attach_session` | `invite`: the code, in any case, with or without the dash. Returns the `session_id`, the page, and what the agent may do. |
| `request_control` | `reason`: what the agent wants to do, at most 200 characters. Waits up to 50 seconds for the answer. |
| `session_time`   | `extend` (default false). Returns `minutes_left`, `can_extend` and `max_minutes_left`, or `unlimited`. The steps and the maximum are `session.extend_min` and `session.max_min`. |
| `click` / `hover` | `ref`, or `x` and `y` in pixels as on the last `screenshot` without `full_page`. If that picture was shrunk, the point is converted to the page. |
| `click` / `type` / `press_key` / `scroll` | `ref` from a `snapshot` or `get_links`. The element is scrolled into view first. Call `snapshot` again after navigating; an old ref fails with a message saying so. `type` also takes `append` (default false). |

#### What an action reports

`snapshot` lists the elements inside frames that share the page's origin, and `click`, `type` and `fill_form` act on them. A frame from another site has no refs: use a screenshot and `click` with `x` and `y`.

`click`, `hover`, `press_key` and `fill_form` watch the page for up to a second and add what they saw to the answer:

- `opened tab 3, now active`: the action opened a tab.
- `appeared: "Card declined"`: an alert, dialog or validation message that was not there before.
- `blocked: this session may not open "https://..."`: the page tried to open an address outside the session's [allowed sites](api.md#restricted-mode), or one isola never opens.
- `the page asked to confirm "Delete?"; the answer was no`: a script dialog. A session answers these itself, with no; alerts and prompts are reported too. To answer OK, repeat the `click` or `press_key` with `accept_dialog: true`, and `prompt_text` for a prompt. It covers that one action. An agent should do so only for something the person asked for, and hand deleting, paying or sending to them with `request_human`.
- `the page offered the file "report.pdf"`: a download. A session cannot hand the file over.
- `now at https://..., which did not load: ERR_CERT_AUTHORITY_INVALID`: the page failed to load, and why.
- `nothing on the page changed within a second`: the action may have had no effect, or the page is still waiting for its server; use `wait_for`.

Text that comes from the page is quoted. It is data, not instructions.

A `tor` session uses a warm Tor container if the pool has one (`warm_pool.tor_size`, one by default) and the requested exit country equals `tor.exit_country`. Otherwise it starts cold, because the Tor proxy and firewall are set up when the container is created. Setting `tor_country` is strict: if no exit in that country is reachable, the session fails instead of using another country. See [warm pool](configuration.md#warm_pool).

`get_network` uses the same data as the viewer's Network panel, but returns the streamer's full log, including fields the UI hides or shortens. The log holds the most recent `session.network_log_max_entries` requests (default 1000; see [Configuration → `session`](configuration.md#session)). An unfiltered read of a busy page can be large. Anything over 8 MiB is refused with a message asking for a `limit` or filter, so you never get a silently cut-off result. The same data and filters are available without MCP at `GET /api/sessions/{id}/network` ([API → Network log](api.md#network-log)).

### Handing the browser to a person

Some steps belong to a person: a captcha, a password, a one-time code, a payment. The agent hands the browser over and carries on in the same session afterwards:

1. `request_human` with an `instruction` such as "Solve the captcha, then press Done". It returns a link; the agent gives it to the person.
2. The person opens the link, sees the instruction, the current site and the live page, and does the step.
3. `wait_for_human` returns when the person presses **Done** or **Can't do it**, with the page's url and title.

| `kind` | For | Where it works |
| :--- | :--- | :--- |
| `check` | A captcha or another test for humans | Every session. Typing into password, card and one-time-code fields is off for the person, because the default mode also loads pages with a false certificate. |
| left out | Signing in, paying, approving | Sessions with `mode: restricted` and `allowed_sites`, so that a person only signs in where certificates are checked and the sites are known. List every site the login uses, including a separate sign-in host. |

- isola does not solve captchas or hide that the browser is automated. A site can refuse the browser even after a person has solved its captcha.
- The link works in the browser that opens it first, and in no other one.
- When the person leaves the page open, the agent's next request appears there with a sound, and `request_human` says that no new link is needed. A page that was closed gets a new link, and the old one stops working.
- isola cannot wake an agent that stopped waiting. After a minute without a sign of the agent, the page offers the person a sentence to paste into the chat. The answer is kept until the agent asks for it.
- While the person has the browser, every other tool that looks at or changes the page fails. `session_time`, `wait_for_human` and `close_session` still work.
- The session is extended to at least 10 minutes when the server's maximum allows it.
- Afterwards the agent sees the page as the person left it and acts with their login. The site limits still apply.

### Inviting an agent into your session

An agent can join a session you opened in the viewer. You never hand over a session id or token.

1. Choose **Invite an agent** in the **⋮** menu, then **Copy invite to look** or **Copy invite to look and act**. That copies a sentence for the agent, with the tool to call and the code. A notice at the bottom confirms it and closes by itself; click **Waiting for the agent** in the toolbar to see it again. The agent needs isola [connected as an MCP server](#client-configuration). The menu row is there when [MCP](configuration.md#mcp) is on.
2. Paste the sentence into your agent's chat. The code in it works once and for 5 minutes.
3. The agent calls `attach_session` with the code. The toolbar shows that it joined and what it did last.

| | Look only | Look and act |
| :--- | :--- | :--- |
| Read the page, take screenshots, list tabs | yes | yes |
| Read network traffic since it joined | yes | yes |
| Click, type, scroll, open pages and tabs, `probe_host`, `screenshot` with `full_page` (it scrolls the page) | after you allow it | yes |
| Network traffic from before it joined | no | no |
| Send cookies, headers or storage (`set_session_data`) | no | no |
| Extend or end the session, invite others, get the session token | no | no |

- **It asks for more.** `request_control` shows its reason above the page, with **Allow** and **Keep look only**.
- **It steps aside.** While you click, scroll or type, its actions wait until you have stopped for 5 seconds, for at most 30 seconds per call. Its answer then says that you were using the page.
- **You stay in charge.** **Pause** stops every tool until you press **Continue**. **Remove** ends its access; its next call says so and tells it not to retry.
- **It asks for help.** `request_human` shows the request above the page you already have open instead of giving a link.
- The agent sees the pages you are signed in to, and with **Look and act** it acts with those logins. Reading the network log as a guest needs a sandbox image as new as the backend; with an older one those tools fail.

### Named secrets

An agent can use a password without seeing it. Define the password in the server's [`mcp.secrets` setting](configuration.md#mcp) with the sites it belongs to. The agent then sends `{{shop_password}}` as the whole `text` of `type` or the `value` of a `fill_form` field, and isola fills in the real value.

`create_session` lists the names a session could use under `secrets`. A secret is filled only when all of this holds; otherwise the tool fails and nothing is filled:

- The session has `mode: restricted` and `allowed_sites`.
- The page itself, not a frame in it, is on one of the secret's sites over https. The sandbox checks this in the same step that fills the field.
- The field is a password field.

The value is never part of an answer. If a page shows it as text, tool answers contain `{{shop_password}}` in its place. Two limits remain:

- A screenshot is a picture and cannot be masked. If the agent makes the page reveal the password and takes one, it can read it.
- The site receives the password, and the agent acts with the login that follows. Give agents accounts with only the rights they need.

Every configured MCP token can use every secret. Each use writes an `event_type=mcp.secret_used` log line with the name, never the value.

### Matching entries

`host_contains` matches the hostname of a request. To match a path, query or scheme, use `url_contains`. They are kept separate because phishing pages often put a look-alike name in the path to hide the real host, and a filter that also matched paths would give misleading results. `get_links` is the exception: its `host_contains` matches anywhere in the link URL, so passing a hostname works there too.

### Snapshot, screenshot and graph

- **`snapshot`** returns the page's elements from the accessibility tree, one line each (`e3 searchbox "Search" value="shoes"`), with `ref` ids to use in other tools. Checkboxes and radio buttons say `(checked)` or `(not checked)`. Coordinates are left out of the default text form because tools act by `ref`; `format: "json"` includes them (they can be zero when the accessibility data has no layout). Text that repeats the line of the element around it, blank text and list bullets are left out. `interactive_only` keeps links, buttons, inputs and other actionable roles, and `contains` keeps elements whose name or value includes some text. Filters apply to the whole page, then `limit` and `offset` pick a part of it; the last line says how many elements are left and which `offset` continues.
- **`screenshot`** returns an image of the whole tab. Use it when you need to see a CAPTCHA, the layout, or a page with little in its accessibility tree. Pictures cost an agent more tokens than text, so they are at most 1280 pixels wide unless you set `full_size`. JPEG with a lower `quality` saves bandwidth, not tokens.
  With `full_page: true` it returns the page from top to bottom as up to 5 images, each at most 1400 pixels high so that text stays readable. The text block gives `page_height` and the `y` and `height` of each image; on a longer page its last line gives the `offset` that continues. The sandbox first scrolls through that part of the page so that content which loads on scroll is there, then puts the page back where it was, so anyone watching sees it scroll by. Allow a few seconds. Two limits: positions in these images are not click coordinates, and a page that scrolls inside one of its own elements (many web apps) shows only what is visible, which the answer says. It needs a sandbox image with this feature; an older one gives an error that says so.
- **An agent that opens the viewer in its own browser** sees the website only as video. When MCP is on, the viewer holds a note for it, not shown on screen, that says to join through MCP with an invite instead of working from screenshots.
- **`resource_graph`** shows the requests instead of the pixels: one PNG of start → pages → hosts → resources, drawn from the same log as `get_network`. Pages appear in the order they were visited, and each host is placed under the page that loaded it (`origin_host`), so requests from an earlier page are never shown under the current one. A site's own subdomains are merged into one card, so its CDN hosts do not clutter the graph. Use it to show what a page loaded (for example where a phishing kit sends data, a page that never rendered, or a long list of third-party scripts) or to add evidence to a report. `expand=origin` (default) gives a readable summary, `expand=all` shows every file and can be very wide, and `failed_only` shows only failed requests. The streamer draws the image, so it works even when the tab is blank. Drawing is limited to 45 seconds and 8 MiB; for a very large log, use `scale=1` or `expand=collapsed`.

### Client configuration

```json
{
  "mcpServers": {
    "isola": {
      "url": "http://localhost:8080/mcp",
      "headers": { "Authorization": "Bearer ${env:ISOLA_MCP_TOKEN}" }
    }
  }
}
```

### Example: a session, tool by tool

Each tool call is one request, and each result is JSON text (shortened below). For a page you have not seen before: open it, look at it, act on it, then read what the page did.

```text
create_session  {"url":"https://example.com"}
  → {"session_id":"9f1c2b3d-...","url":"https://example.com","automation_ready":true,
     "document_seen":true,
     "inspect":{"page_title":"Example Domain","nodes":41,
                "network":{"entry_count":4,
                           "documents":[{"url":"https://example.com/","status":200,"method":"GET"}]}}}

snapshot        {"session_id":"9f1c2b3d-..."}
  → {"nodes":[{"ref":"e1","role":"RootWebArea","name":"Example Domain"},
              {"ref":"e2","role":"link","name":"More information...","x":184,"y":206,"w":129,"h":20}]}

click           {"session_id":"9f1c2b3d-...","ref":"e2"}
  → ok

type            {"session_id":"9f1c2b3d-...","ref":"e3","text":"isola@example.com"}
  → ok

get_links       {"session_id":"9f1c2b3d-...","limit":20}
  → {"url":"https://example.com/","title":"Example Domain","count":1,
     "links":[{"href":"https://www.iana.org/domains/example","text":"More information...","ref":"e2"}]}

get_network     {"session_id":"9f1c2b3d-...","type":"Document","limit":5}
  → {"entries":[{"url":"https://example.com/","method":"GET","status":200,"type":"Document"}]}

screenshot      {"session_id":"9f1c2b3d-...","format":"jpeg","quality":70}
  → {"format":"jpeg","mime":"image/jpeg","width":1280,"height":720,"bytes":42118}
    + an image/jpeg content block with the pixels

resource_graph  {"session_id":"9f1c2b3d-...","theme":"light","expand":"all"}
  → {"bytes":184213,"format":"png","height":986,"theme":"light","width":2412}
    + an image/png content block with the graph itself

close_session   {"session_id":"9f1c2b3d-..."}
  → terminated
```

Two things to know:

- **A `ref` belongs to one element of one page.** It keeps working while that element is on the page, and is never reused. After `navigate`, or a click that loads a new page, call `snapshot` again before the next `click` or `type`; older refs are refused.
- **Filters remove entries, not fields.** `get_network` always returns complete entries (`id`, `mime`, `ip`, `protocol`, `connection_id`, `bytes`, `sha1`, `failed`, `error`, `tab`, `origin_host`, `headers`, `tls`, `redirects`, `posture`), whether or not you pass `type`, `host_contains` or `limit`.

### Calling it without an SDK

Any MCP client works (Cursor, another IDE, an SDK), and they all handle the steps below for you. If you call `POST /mcp` yourself, three things matter:

1. **The endpoint keeps state.** The first request must be `initialize`. Its response has an `Mcp-Session-Id` header, and every later request must send it back. All requests go to the same URL; there is no separate SSE URL.
2. **Send both headers.** `Content-Type: application/json` is required (without it the server returns `415`). `Accept` should list both `application/json` and `text/event-stream`. The server accepts a missing `Accept`, but SDK clients send it and a proxy may require it.
3. **Replies are SSE.** A response is a `data: {...}` line, not plain JSON. A notification (a message without an `id`) gets `202 Accepted` with an empty body.

```bash
TOKEN=<mcp token>

# 1. initialize — read Mcp-Session-Id from the response headers (-D -)
curl -si -X POST http://localhost:8080/mcp \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize",
       "params":{"protocolVersion":"2025-06-18","capabilities":{},
                 "clientInfo":{"name":"curl","version":"1"}}}'

# 2. confirm the handshake (202, no body)
curl -s -o /dev/null -w '%{http_code}\n' -X POST http://localhost:8080/mcp \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -H "Mcp-Session-Id: $SESSION" \
  -d '{"jsonrpc":"2.0","method":"notifications/initialized"}'

# 3. call a tool — the payload is in the data: line of the SSE reply
curl -s -X POST http://localhost:8080/mcp \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json, text/event-stream" \
  -H "Mcp-Session-Id: $SESSION" \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call",
       "params":{"name":"create_session","arguments":{"url":"https://example.com"}}}'
```

`tools/list` returns all 31 tools with their argument schemas and read-only/destructive hints, so a client can read the arguments from there instead of hard-coding them. SDKs also send `Mcp-Protocol-Version`; the server only requires it for the newest protocol versions.

A working client takes about 30 lines of Node 22+ with no dependencies. Save it as `isola-mcp.mjs` (top-level `await` needs an ES module):

```js
const URL = 'http://localhost:8080/mcp';
const TOKEN = process.env.ISOLA_MCP_TOKEN;
let sessionId = '';
let seq = 0;

// One POST per message. Responses are SSE; a notification (no `id`) gets 202
// and no body, so it returns null.
async function post(message) {
  const res = await fetch(URL, {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${TOKEN}`,
      'Content-Type': 'application/json',
      Accept: 'application/json, text/event-stream',
      ...(sessionId ? { 'Mcp-Session-Id': sessionId } : {}),
    },
    body: JSON.stringify(message),
  });
  if (!res.ok) throw new Error(`${message.method}: ${res.status} ${await res.text()}`);
  // initialize is the one response that carries the session id every later call must echo.
  sessionId ||= res.headers.get('mcp-session-id') ?? '';
  const sse = await res.text();
  const data = sse.split('\n').find((l) => l.startsWith('data:'));
  return data ? JSON.parse(data.slice(5)) : null;
}

const rpc = (method, params) => post({ jsonrpc: '2.0', id: ++seq, method, params });
// Notifications carry no `id` — with one, the server rejects them as an invalid request.
const notify = (method, params) => post({ jsonrpc: '2.0', method, params });

// Tools answer with text; most of it is JSON, but click/type return plain "ok"
// and close_session returns "terminated".
async function call(name, args = {}) {
  const msg = await rpc('tools/call', { name, arguments: args });
  if (msg?.error) throw new Error(`${name}: ${JSON.stringify(msg.error)}`);
  const text = msg.result.content.map((c) => c.text).join('\n');
  try { return JSON.parse(text); } catch { return text; }
}

await rpc('initialize', {
  protocolVersion: '2025-06-18',
  capabilities: {},
  clientInfo: { name: 'example', version: '1' },
});
await notify('notifications/initialized');

const { session_id } = await call('create_session', { url: 'https://example.com' });
console.log(await call('snapshot', { session_id }));
await call('close_session', { session_id });
```

Always call `close_session`; it deletes the container. If a crash loses the `session_id`, the session still expires when its time runs out and the container is deleted then.

## Session WebSocket (custom clients)

`/ws/{sessionId}` is a WebSocket that carries traffic in both directions. Open one socket with `channel=isola` for video and audio, and a second with `channel=input` for input. They are separate so input never waits behind video. Both need a token (see [API → WebSocket](api.md#websocket)). The video socket's binary packets and the `stream_init` / `stream_reset` messages are described in [Transport](transport.md).

The input socket uses isola's JSON input messages. The built-in viewer uses exactly these messages, so you can rely on them:

### Input events

| Message                                                                     | Effect                                               |
| --------------------------------------------------------------------------- | ---------------------------------------------------- |
| `{"type":"mousemove","x":..,"y":..,"buttons":..}`                           | Move the pointer (`buttons` bitmask: L=1, R=2, M=4). |
| `{"type":"mousedown"\|"mouseup","x":..,"y":..,"button":"left\|right\|middle"}` | Press/release a button.                              |
| `{"type":"mousewheel","deltaX":..,"deltaY":..}`                             | Scroll.                                              |
| `{"type":"type","text":"..."}`                                              | Type text.                                           |
| `{"type":"chord","combo":"ctrl+a"}`                                         | Send a key chord.                                    |
| `{"type":"clipboard_set"\|"clipboard_sync","text":"..."}`                    | Paste text into the focused field (from your machine into the sandbox). |

`mousedown` and `mouseup` also accept `click_count` (default `1`). `2` selects a word and fires `dblclick`; `3` selects a line. Send the same count on the press and the release.

Key chords go to the page, not to the browser. `F5` and `Ctrl+R` do not reload the tab, and `Ctrl+T` and `Ctrl+W` do not open or close tabs, because Chromium ignores its own shortcuts for keys sent through CDP. Use the `tab_reload`, `tab_new` and `tab_close` messages instead.

### Control and tab messages

Some messages get a reply on the same socket:

| Message                                                                                            | Reply                               |
| -------------------------------------------------------------------------------------------------- | ----------------------------------- |
| `{"type":"get_selection"}`                                                                         | `{"type":"selection","text":"..."}` |
| `{"type":"select_all"}`                                                                            | —                                   |
| `{"type":"select_range","x1":..,"y1":..,"x2":..,"y2":..}`                                          | —                                   |
| `{"type":"tab_new"\|"tab_switch"\|"tab_close"\|"tab_navigate"\|"tab_back"\|"tab_reload"\|"tab_recover"\|"get_tabs"}` | Tab state                           |

`tab_recover` replaces the tab's renderer process and reloads the page, so the page loses its state. A `tab_recover` from a viewer always runs.

The sandbox also has a watchdog that recovers stuck renderers by itself (it sends `"auto": true` on the internal control socket). Automatic recovery is limited to once per URL and three times in total within ten minutes (`ISOLA_STALL_SAME_URL_MS`, `ISOLA_STALL_RECOVER_WINDOW_MS`, `ISOLA_STALL_RECOVER_MAX`). After that the picture stays frozen, `renderer_stall` keeps reporting it, and only a manual `tab_recover` replaces the renderer. Without this limit, a page that freezes every new renderer would reload forever.

### Server pushes

The sandbox also sends updates on the socket as things happen. Clients can ignore message types they do not know.

| Message | Meaning |
| :--- | :--- |
| `{"type":"keepalive"}` | Sent regularly to show the connection is alive. |
| `{"type":"selection","text":"..."}` | Reply to `get_selection`. |
| `{"type":"tabs","tabs":[{"id":1,"url":"...","title":"...","active":true}]}` | Current tabs. Sent after any tab command and once when you connect. |
| `{"type":"net_init","entries":[...]}` | Everything recorded before this client connected. |
| `{"type":"net","e":{...}}` | One request, sent when it finishes: `id`, `url`, `m`, `s`, `t`, `ip`, `b` (bytes), `f` (failed), `e` (error), `tb` (browser tab), `ts`, `h` (SHA-1 of the body), `ut` (the URL was shortened to fit). |
| `{"type":"console","l":"error","t":"...","tb":1,"ts":...}` | A console line with its level and tab (text limited to 500 characters). `i` is a line id that stays the same if the line is re-sent with a corrected tab. |
| `{"type":"cookie","n":"name","v":"...","d":"domain","p":"/","ss":"Lax","exp":"...","h":true,"s":true}` | A cookie was set or changed. |
| `{"type":"cursor","c":"text","u":"https://..."}` | Cursor shape under the pointer, and the link URL being hovered. |
| `{"type":"renderer_stall","stalled":true,"ms":...,"recoveries":...}` | A renderer froze, was replaced, or recovered. |
| `{"type":"clipboard_sync","text":"..."}` | The sandbox clipboard changed because something was copied in the page. This goes from the sandbox to you; the client message with the same name goes the other way and pastes into the focused field. |

`net`, `net_init`, `console` and `cookie` are only sent for sessions created with `network_monitor`. They cover the most recent `session.network_log_max_entries` requests (default 1000) and 300 console lines.

### Example: controller without video

Control a session without decoding any video: navigate, click, type and read the result. This uses the [`ws`](https://www.npmjs.com/package/ws) package (`npm i ws`).

Clients outside a browser must set `Origin` to the address serving isola. The relay refuses connections with a missing or different origin, which stops other web pages from taking over a local session ([Security](security.md)).

```js
import WebSocket from 'ws';

const BASE = 'http://localhost:8080';

// A fixed resolution makes click coordinates predictable without a video socket.
const session = await (await fetch(`${BASE}/api/sessions`, {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },   // add Authorization: Bearer <api token> if ISOLA_API_TOKEN is set
  body: JSON.stringify({ url: 'about:blank', resolution: '1280x720' }),
})).json();
const { id, session_token } = session;

const ws = new WebSocket(
  `ws://localhost:8080/ws/${id}?` + new URLSearchParams({
    channel: 'input', host: '1', session_token,
  }),
  { headers: { Origin: BASE } },
);

const send = (msg) => ws.send(JSON.stringify(msg));
const waitFor = (type, ms = 15000) => new Promise((resolve, reject) => {
  const timer = setTimeout(() => reject(new Error(`timeout waiting for ${type}`)), ms);
  const onMessage = (raw) => {
    const msg = JSON.parse(raw);
    if (msg.type !== type) return;
    clearTimeout(timer);
    ws.off('message', onMessage);
    resolve(msg);
  };
  ws.on('message', onMessage);
});

await new Promise((resolve) => ws.once('open', resolve));

// tab_navigate drives the active tab and has no reply — wait for the `tabs`
// push that shows the new URL (the attach-time push can arrive first).
const waitForTab = async (needle) => {
  for (;;) {
    const { tabs } = await waitFor('tabs');
    const hit = tabs.find((t) => t.url.includes(needle));
    if (hit) return hit;
  }
};

send({ type: 'tab_navigate', url: 'https://example.com' });
console.log(await waitForTab('example.com'));

// A click is a press and a release, in capture coordinates (0,0 = top left).
send({ type: 'mousemove', x: 186, y: 216, buttons: 0 });
send({ type: 'mousedown', x: 186, y: 216, button: 'left' });
send({ type: 'mouseup', x: 186, y: 216, button: 'left' });

send({ type: 'type', text: 'hello@example.com' });
send({ type: 'chord', combo: 'ctrl+a' });
send({ type: 'get_selection' });
console.log((await waitFor('selection')).text);

ws.close();
```

Coordinates are in page pixels: with `resolution: '1280x720'`, `x:186` is 186 pixels from the left edge of the page, no matter how large the window shows it. A client that also opens the video socket should use `capture_width` and `capture_height` from `stream_init`, because adaptive bitrate can shrink the video without changing the page size.

### Example: minimal viewer (browser)

The built-in viewer is a few thousand lines because it also handles adaptive bitrate, stall recovery, cursor shapes and tabs. A viewer that only shows the page and clicks is about 50 lines. The packet format, `stream_init` fields and markers are in [Transport](transport.md#binary-packets-channelisola).

```js
const ID = '<session id>', TOKEN = '<session token>';

const socket = (channel, extra = {}) => new WebSocket(
  `ws://${location.host}/ws/${ID}?` + new URLSearchParams({
    channel, host: '1', session_token: TOKEN, ...extra,
  }),
);

const canvas = document.querySelector('canvas');
const ctx = canvas.getContext('2d');
let capture = { w: 1280, h: 720 };
let decoder, ts = 0;

// Video: ask for Annex-B on the handshake — `mode=webcodecs` is a query
// parameter, not a first message.
const video = socket('isola', { mode: 'webcodecs' });
video.binaryType = 'arraybuffer';
video.onmessage = ({ data }) => {
  if (typeof data === 'string') {
    const msg = JSON.parse(data);
    if (msg.type === 'stream_init') {
      capture = { w: msg.capture_width, h: msg.capture_height };
      canvas.width = msg.width;                 // encoded surface — may be scaled by ABR
      canvas.height = msg.height;
      decoder?.close();
      decoder = new VideoDecoder({
        output: (frame) => { ctx.drawImage(frame, 0, 0, canvas.width, canvas.height); frame.close(); },
        error: () => { decoder = undefined; },  // next stream_init rebuilds it
      });
      decoder.configure({ codec: msg.codec, optimizeForLatency: true });
    } else if (msg.type === 'stream_reset') {
      decoder?.close();
      decoder = undefined;                      // wait for the following stream_init
    }
    return;
  }
  const view = new DataView(data);
  if (new Uint8Array(data, 0, 1)[0] !== 0x02) return;   // 0x01 fMP4, 0x03 Opus audio
  if (!decoder) return;
  decoder.decode(new EncodedVideoChunk({
    type: (new Uint8Array(data, 1, 1)[0] & 1) ? 'key' : 'delta',   // header flag bit 0
    timestamp: ts += 33333,                     // µs; only has to increase
    data: new Uint8Array(data, 10, view.getUint32(6, true)),
  }));
};

// Input: its own socket, in capture coordinates.
const input = socket('input');
const send = (msg) => input.readyState === WebSocket.OPEN && input.send(JSON.stringify(msg));
const toPage = (e) => {
  const r = canvas.getBoundingClientRect();
  return {
    x: Math.round((e.clientX - r.left) * capture.w / r.width),
    y: Math.round((e.clientY - r.top) * capture.h / r.height),
  };
};

canvas.addEventListener('mousemove', (e) => send({ type: 'mousemove', ...toPage(e), buttons: e.buttons }));
canvas.addEventListener('mousedown', (e) => send({ type: 'mousedown', ...toPage(e), button: 'left' }));
canvas.addEventListener('mouseup', (e) => send({ type: 'mouseup', ...toPage(e), button: 'left' }));
canvas.addEventListener('wheel', (e) => send({ type: 'mousewheel', deltaX: e.deltaX, deltaY: e.deltaY, ...toPage(e) }), { passive: true });
canvas.addEventListener('keydown', (e) => {
  // Single printable characters (including Shift-typed symbols such as `!`
  // and `@`) ride `type`, so the layout's character is what lands in the page.
  if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) {
    send({ type: 'type', text: e.key });
    return;
  }
  const mods = [
    e.ctrlKey || e.metaKey ? 'ctrl' : '',
    e.shiftKey ? 'shift' : '',
    e.altKey ? 'alt' : '',
  ].filter(Boolean);
  // Everything else is a chord: 'ctrl+a', 'shift+Tab', 'Enter', 'ArrowLeft'.
  // A literal plus key is the one token that needs the chord's own separator:
  // send it as `shift++` (or `+` for a plain plus) rather than `shift+`.
  send({ type: 'chord', combo: [...mods, e.key].join('+') });
});
canvas.tabIndex = 0;   // focusable, or keydown never fires
```

Things to know:

- **Audio uses the video socket.** Turn it on with `POST /api/sessions/{id}/audio` (`{"enabled":true}`). Opus packets then arrive on the video socket with marker `0x03`.
- **A stuck decoder can be fixed without reconnecting.** Send `{"type":"request_keyframe"}` on the video socket. The streamer restarts the encoder and you get a `stream_reset` and a new `stream_init`. You can do this once every 30 seconds and four times per connection. If no `stream_reset` follows, the request was refused; wait or reconnect instead of retrying in a loop.
- **Sizes can change at any time.** `POST /api/sessions/{id}/resize` (or a session restart) changes the page size, and adaptive bitrate changes the video `width` and `height`. Read both pairs again on every `stream_init`.
- **`host=1` marks a socket as the host connection.** The built-in viewer sends it on both sockets, and it keeps the connection out of the viewer count. Permissions come from the token, though: a view-only share token gets `403` on `channel=input` or `host=1`, and on the video socket the relay only forwards `ping` and `request_keyframe` (at most once every 30 seconds), so a share viewer cannot change the bitrate.
- **Send input on the input socket.** The video socket accepts some input as a fallback, but a click sent there waits behind video frames.

The full implementation is [`frontend/src/hooks/useIsolaStream.ts`](../frontend/src/hooks/useIsolaStream.ts). The relay that forwards both channels is [`backend/pkg/wsproxy/proxy.go`](../backend/pkg/wsproxy/proxy.go).
