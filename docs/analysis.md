# Traffic analysis and evidence

What isola records about a page, how to read it, and how to hand it off. The
same data is available in the viewer's **Analysis** panel (under the stream, or
at `/session/<id>/network`), over REST (`GET /api/sessions/{id}/network`, see
[API](api.md#network-log)) and over MCP (`get_network`, see
[Automation](automation.md)). The panel is view-only; raw CDP is never exposed
to the client.

## Analysis panel

| Tab | Shows |
| :--- | :--- |
| **Network** | Every request: method, status, type, size, source IP. Filter by tab, text or `flagged`; **filters** adds method, status family and type. The docked panel shows the main columns: click a row for the rest, or open the panel in a new tab to see them all. |
| **Graph** | The initiator → host → resource chain, colour-coded by resource class. |
| **Domains** | One row per host: request count, bytes, resolved IPs and that host's latest requests. |
| **Headers** | Document response headers, TLS certificate summary and a security-header posture grade (HSTS, CSP, frame protection, nosniff, Referrer-Policy, Permissions-Policy, COOP/COEP). |
| **Trackers** | Third-party hosts, known tracker families, beacons, cookie-family fingerprints. |
| **Recon** | On-demand passive DNS/PTR/ASN/CNAME plus bounded active probes. |
| **Console** | Console output for the selected tab, with errors and warnings highlighted. |
| **Cookies** | Name, value, domain, path, expiry, SameSite and flags: what the page tried to plant. |

## Request labels and flags

Each request carries its redirect chain (status and TTFB per hop), cache and
service-worker badges, first/third-party and tracker labels, and `origin_host`
(the navigation the request belongs to; an iframe inherits its parent).

Requests are flagged on IP-literal hosts, plain `http`, risky TLDs,
random-looking hostnames and odd ports. A domain row inherits its worst
request's flags.

## TLS verdicts

The sandbox browser ignores certificate errors on purpose, so a phishing page
with a broken chain still renders (except in
[restricted mode](api.md#restricted-mode)). The traffic log reports CDP's own
`tls.security_state` (`insecure` / `insecure-broken` / `neutral`) instead of
treating the transport as safe, and header posture grades are capped when the
transport is not trustworthy. See [API → Recon intelligence](api.md#recon-intelligence).

## Recon

Recon is scoped so it can be pointed at a live host:

- **Passive** mode uses DNS only (Team Cymru TXT for ASN; WHOIS/43 is outside
  the allowlist).
- **Active** mode makes one bounded GET per check (8 s, 2 MiB, at most 3
  redirects on the same registrable domain): `robots.txt`, `sitemap`,
  `security.txt`, `/.well-known`, favicon hash.
- Targets that resolve to a private address are refused, and no third-party
  provider is contacted.
- The proxied reply is capped at 4 MiB and answers `502` rather than a
  truncated `200`.

Nothing leaves the sandbox until you name a host. Which outside services can be
reached is listed in [Third parties](third-parties.md).

## Evidence and hand-off

- **Record** (opt-in, `ISOLA_CAPTURE_ENABLED=true`) saves every response body
  the sandbox downloads, deduplicated by SHA-256, as a readable URL tree under
  `$ISOLA_DATA_DIR/captures/<session_id>/files/<host>/<path>…` with `index.txt`
  and `meta.json`. Archives outlive the session and download individually or as
  a zip. Retention, per-file, per-session and total quotas are enforced. It is
  opt-in because it writes real bytes to host disk.
- **Captured bytes are treated as hostile.** They are served as
  `Content-Disposition: attachment` with `nosniff`, outside the app origin. The
  viewer previews text and images only and shows HTML as source.
- **Blind spots:** memory-cache hits, `blob:`/`data:` payloads, media
  responses, WebSocket/SSE frames, POST bodies, worker/OOPIF traffic, and
  anything after a container crash mid-record. For byte-level truth you still
  need a proxy you control.
- **Share links** are view-only, per session, listable and revocable. Send one
  to a second responder instead of your session token. A share link is still a
  bearer credential; revoke it when the review ends.
- **`graph.png`** renders the captured network headlessly (`theme=dark|light`);
  MCP `resource_graph` returns the same image.

Details: [API → Resource capture](api.md#resource-capture),
[API → Shares](api.md#shares), [Configuration](configuration.md#capture).

## A triage, end to end

```bash
# 1. Launch: the container is created here.
curl -s -X POST http://localhost:8080/api/sessions \
  -H "Content-Type: application/json" \
  -d '{"url":"https://suspicious.example","network_monitor":true,
       "timezone":"Europe/Stockholm","locale":"sv-SE"}' | tee /tmp/s.json

ID=$(jq -r .id /tmp/s.json); TOKEN=$(jq -r .session_token /tmp/s.json)

# 2. Collect traffic with headers, TLS verdicts, redirects and tracker labels.
#    (MCP: get_network, with the same type/host_contains/url_contains/limit filters.)
curl -s "http://localhost:8080/api/sessions/$ID/network?limit=200" \
  -H "X-Session-Token: $TOKEN"

# 3. Recon a host seen in that traffic (passive first, active on request).
curl -s "http://localhost:8080/api/sessions/$ID/intel?host=suspicious.example&mode=dns" \
  -H "X-Session-Token: $TOKEN"

# 4. Render the request graph for the ticket.
curl -s -o graph.png "http://localhost:8080/api/sessions/$ID/graph.png?theme=light" \
  -H "X-Session-Token: $TOKEN"

# 5. Optional: record every downloaded body, stop, then export the archive.
REC=$(curl -s -X POST "http://localhost:8080/api/sessions/$ID/capture/start" \
  -H "X-Session-Token: $TOKEN")
ARCHIVE=$(jq -r .archive_id <<<"$REC"); KEY=$(jq -r .archive_key <<<"$REC")
# ... visit the page ...
curl -s -X POST "http://localhost:8080/api/sessions/$ID/capture/stop" -H "X-Session-Token: $TOKEN"
curl -s -o "$ARCHIVE.zip" "http://localhost:8080/api/captures/$ARCHIVE/download" \
  -H "Authorization: Bearer $KEY"
```

## Screenshots

Synthetic capture: `*.example` hosts, TEST-NET addresses and a documentation
ASN. No live host was visited; every value is demo data.

| Requests: flags on the row | Row detail: 301 → 302 chain, TTFB, saved hash |
| :---: | :---: |
| ![Request list](./images/demo-analysis-network.png) | ![Redirect chain and failure detail](./images/demo-analysis-redirects.png) |
| **Request graph: pages, hosts, exfil node in red** | **Headers, posture and TLS verdict** |
| ![Request graph](./images/demo-analysis-graph.png) | ![Document headers and posture](./images/demo-analysis-headers.png) |
| **Trackers, beacons and cookie families** | **Passive DNS and bounded probes** |
| ![Tracker inventory](./images/demo-analysis-trackers.png) | ![Recon results](./images/demo-analysis-recon.png) |
| **Cookie jar the page planted** | **Console errors and mixed content** |
| ![Cookies](./images/demo-analysis-cookies.png) | ![Console output](./images/demo-analysis-console.png) |
