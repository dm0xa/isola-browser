# Third parties

isola has no telemetry, analytics or update checks. The control plane and the viewer only talk to your own instance.

Recon (`/api/sessions/{id}/intel`, the panel's **Recon** tab, and the `host_intel` / `probe_host` MCP tools) only contacts the host you name, your DNS resolver, and one DNS TXT lookup for ASN data. It does not use RDAP, certificate-transparency search or the Wayback Machine.

| Party | Used for | When | What it sees |
| :--- | :--- | :--- | :--- |
| Your DNS resolver (default `1.1.1.1`, `8.8.8.8`, `9.9.9.9`; plain, DoT or DoH) | `A`/`AAAA`, CNAME and PTR lookups, and the ASN TXT query | Every `host_intel` call and every probe (the hostname must resolve) | The hostname or IP you are looking up |
| Team Cymru | ASN, network prefix, country, organisation | `host_intel`, once per resolved public IP | That IP, as a DNS name (`<reversed-ip>.origin.asn.cymru.com`) sent through your resolver |
| The target host | `robots.txt`, `security.txt` (and `/security.txt`), `sitemap.xml`, `/.well-known/change-password`, `favicon.ico` | `probe_host` with the default checks | A request from the sandbox with `User-Agent: isola-recon/1.0 (+https://github.com/dm0xa/isola-browser)` |

DNS cannot be avoided, because the sandbox has to resolve a host to reach it. Set `dns.servers` / `ISOLA_DNS_SERVERS` to a resolver you trust, or use DoT or DoH (`dns.mode`). The ASN lookup goes through the same resolver.

Outside recon, the only external contact is:

| Party | When |
| :--- | :--- |
| DuckDuckGo | Only when someone types a search phrase (not a URL) into the session's address bar. The sandbox browser goes there; the control plane never contacts it. |

The UI loads nothing from outside: no web fonts, no CDN and no third-party scripts.

## Turning recon off

| Setting | Env | Effect |
| :--- | :--- | :--- |
| `intel.enabled` | `ISOLA_INTEL_ENABLED` | Turns recon on or off. When `false`, `/intel` returns `403`, the panel hides its recon actions, and the MCP tools return an error. Recon is the only feature that sends requests on a user's behalf, so turn it off when a deployment must stay fully passive. |

Recon is on by default, but it sends nothing until someone names a host.

## Networks that inspect TLS

Recon checks TLS certificates. On a network that intercepts TLS (for example a corporate proxy), the sandbox does not trust the proxy's root certificate, so every probe fails with:

```
Get "https://example.com/robots.txt": tls: failed to verify certificate:
x509: certificate signed by unknown authority
```

The browser still works because Chromium runs with `--ignore-certificate-errors` (except in [restricted mode](api.md#restricted-mode), where such pages do not load). Recon does not ignore certificate errors. The Headers tab still shows what Chromium received, along with the browser's verdict (CDP `securityState`). A response that only loaded because certificate errors were ignored is labelled `untrusted cert`, and its posture grade is capped at `C`.

Add the proxy's root certificate instead of turning off verification:

```yaml
# config.yaml
intel:
  ca_file: /etc/ssl/certs/corporate-root.pem
```

```bash
# or via env
ISOLA_INTEL_CA_FILE=/path/to/corporate-root.pem
```

The control plane reads the PEM file at startup and fails to start if it cannot read it. It passes the file to the session container as `INTEL_CA_PEM`, where it is added to the certificate store used by recon only. `GET /api/config` reports `intel_ca_configured`, so you can check it was picked up. Tor sessions are not affected, because their traffic does not go through the proxy.

With the bundled Compose stack, the PEM file must be readable inside the backend container. Put it in `certs/` (ignored by git) and point the variable at the mounted path:

```bash
# .env
ISOLA_INTEL_CA_FILE=/etc/isola/certs/corporate-root.pem
```

```bash
mkdir -p certs && cp /path/to/corporate-root.pem certs/
docker compose up -d --force-recreate isola
```

## Tor sessions

In a Tor session, recon uses the same Tor connection as the browser:

- **HTTP probes** go through the Tor SOCKS proxy (`socks5://127.0.0.1:9050`). The container firewall only allows Tor traffic, so a direct request would be blocked. The proxy also receives the hostname, so the name is resolved inside Tor.
- **DNS lookups** go to Tor's DNS port (`127.0.0.1:5353`), not your configured resolver. `A`, `AAAA` and `PTR` work as usual.
- **ASN and organisation lookups do not work under Tor.** They need a TXT query, and Tor's DNS port does not answer TXT queries. The result says so in `notes`.

To turn recon off for Tor sessions, set `intel.enabled: false` on that deployment. Tor is set per session, not per feature.

## What stays in the sandbox

Request and response metadata, response headers, cookies, bodies, console output and screenshots stay inside the session. Posture grading, tracker detection and cookie fingerprinting run in the streamer process; nothing is sent to an outside service for scoring.

## Checking it yourself

```bash
# Every outbound URL in the recon code. Probes build their URLs from the host
# you name, so the list is short.
grep -rn 'https://' browsers/isola-streamer/intel.go

# Provider checks do not exist, so they are rejected before anything is sent:
curl -s "http://localhost:8080/api/sessions/$ID/intel?host=example.com&checks=rdap" \
  -H "X-Session-Token: $TOKEN"
# -> 400 {"error":"invalid_intel_query","detail":"unknown check: rdap"}
```
