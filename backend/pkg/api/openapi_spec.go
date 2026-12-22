package api

// getOpenAPISpec returns the OpenAPI 3.0.3 specification as a byte slice.
// The literal is built once: GET /api/openapi.json is unauthenticated and
// exempt from the rate limiter, so converting 28 KB of string per request
// allocated and copied the whole document on every hit.
func getOpenAPISpec() []byte {
	return openAPISpec
}

var openAPISpec = []byte(`{
  "openapi": "3.0.3",
  "info": {
    "title": "Isola Remote Browser API",
    "description": "REST API for creating, managing, and sharing remote browser sessions. Supports session token-based access for ownership control on all session operations.",
    "version": "1.0.0",
    "contact": {
      "name": "Isola",
      "url": "https://github.com/dm0xa/isola-browser"
    },
    "license": {
      "name": "MIT"
    }
  },
  "servers": [
    {
      "url": "http://localhost:8080",
      "description": "Local development"
    }
  ],
  "tags": [
    {
      "name": "Sessions",
      "description": "Remote browser session lifecycle"
    },
    {
      "name": "Shares",
      "description": "View-only share links for sessions"
    },
    {
      "name": "Agent",
      "description": "The AI agent a person invited into their session"
    },
    {
      "name": "Config",
      "description": "Client-visible configuration"
    },
    {
      "name": "Capture",
      "description": "Resource archives recorded from a session"
    }
  ],
  "components": {
    "securitySchemes": {
      "sessionToken": {
        "type": "apiKey",
        "in": "header",
        "name": "X-Session-Token",
        "description": "Session control token returned on session creation. Grants owner-level access to a specific session."
      },
      "archiveKey": {
        "type": "apiKey",
        "in": "header",
        "name": "Authorization",
        "description": "Archive key returned by POST /api/sessions/{id}/capture/start, sent as 'Bearer <archive_key>'. Required to read or delete an archive; the operator listing uses the create-gate API token instead."
      }
    },
    "schemas": {
      "Session": {
        "type": "object",
        "properties": {
          "id": { "type": "string", "format": "uuid", "description": "Unique session identifier" },
          "user_id": { "type": "string", "format": "uuid", "description": "Owner user ID (anonymous sessions use all-zero UUID)" },
          "status": { "type": "string", "enum": ["provisioning", "running", "terminated", "error"], "description": "Current session status" },
          "error_code": { "type": "string", "enum": ["sandbox_publish_unreachable", "sandbox_exited", "stream_not_ready", "mode_unsupported", "create_failed"], "description": "Stable reason the session failed to launch; present only when status is error. sandbox_publish_unreachable: the container runtime stopped forwarding published ports (the sandbox itself may be alive); sandbox_exited: the container shut itself down before its streamer answered (a Tor circuit that missed the bootstrap deadline, or a dead browser process); stream_not_ready: the container stayed up but the streamer never answered before the readiness deadline; mode_unsupported: the browser image does not enforce restricted mode, usually because it is older than the server; create_failed: any other launch error." },
          "container_id": { "type": "string", "description": "Docker container ID" },
          "container_host": { "type": "string", "description": "Container network address" },
          "container_port": { "type": "integer", "description": "Container stream port" },
          "target_url": { "type": "string", "description": "URL loaded in the remote browser" },
          "resolution": { "type": "string", "example": "1280x720", "description": "Browser viewport resolution" },
          "browser_type": { "type": "string", "enum": ["chromium"], "description": "Browser engine (Isola always runs Electron/Chromium)" },
          "transport": { "type": "string", "enum": ["isola"], "description": "Streaming transport protocol" },
          "tor_enabled": { "type": "boolean", "default": false, "description": "Whether session traffic is routed through Tor SOCKS5 proxy" },
          "tor_country": { "type": "string", "description": "Pinned Tor exit country/countries (ISO 3166-1 alpha-2, comma-separated) when Tor is enabled" },
          "tor_exit_ip": { "type": "string", "description": "Tor exit relay IP the session's circuit used when it became ready. Omitted when unknown. Not refreshed; Tor may rotate circuits." },
          "tor_exit_country": { "type": "string", "description": "GeoIP country of tor_exit_ip (ISO 3166-1 alpha-2), an estimate. Omitted when unknown." },
          "timezone": { "type": "string", "description": "Page-visible IANA timezone the session launched with (e.g. Europe/Stockholm)" },
          "locale": { "type": "string", "description": "Page-visible BCP-47 locale the session launched with (e.g. sv-SE)" },
          "mode": { "type": "string", "enum": ["restricted"], "description": "Present only on restricted sessions; hostile is the default" },
          "allowed_sites": { "type": "array", "items": { "type": "string" }, "description": "Sites a restricted session may open, subdomains included. Omitted when there is no limit" },
          "created_at": { "type": "string", "format": "date-time" },
          "expires_at": { "type": "string", "format": "date-time", "nullable": true },
          "terminated_at": { "type": "string", "format": "date-time", "nullable": true },
          "last_activity_at": { "type": "string", "format": "date-time", "nullable": true }
        }
      },
      "SessionWithMeta": {
        "allOf": [
          { "$ref": "#/components/schemas/Session" },
          {
            "type": "object",
            "properties": {
              "session_token": { "type": "string", "description": "Control token (only returned for session owner)" },
              "ws_url": { "type": "string", "example": "/ws/550e8400-e29b-41d4-a716-446655440000" },
              "cdp_url": { "type": "string", "example": "/ws/550e8400-e29b-41d4-a716-446655440000?channel=input", "description": "Compatibility field: resolves to the Isola input channel, not raw CDP" },
              "remaining_min": { "type": "integer", "description": "Minutes until expiry (-1 = unlimited)" },
              "extend_available": { "type": "boolean", "description": "Whether session can be extended" },
              "max_expires_at": { "type": "string", "format": "date-time", "nullable": true },
              "viewer_count": { "type": "integer", "description": "Number of active viewers" }
            }
          }
        ]
      },
      "CreateSessionRequest": {
        "type": "object",
        "required": ["url"],
        "properties": {
          "url": { "type": "string", "description": "Target URL to load in the remote browser", "example": "https://example.com" },
          "resolution": { "type": "string", "default": "1280x720", "example": "1920x1080" },
          "browser_type": { "type": "string", "enum": ["chromium"], "default": "chromium" },
          "browser_theme": { "type": "string", "enum": ["light", "dark", "auto"], "default": "dark" },
          "transport": { "type": "string", "enum": ["isola"], "default": "isola", "description": "Streaming transport protocol (Isola only)." },
          "tor_enabled": { "type": "boolean", "default": false },
          "tor_country": { "type": "string", "description": "Pin Tor exits to one or more ISO 3166-1 alpha-2 countries (e.g. 'se' or 'se,no'). Requires tor_enabled." },
          "timezone": { "type": "string", "description": "Page-visible IANA timezone (e.g. 'Europe/Stockholm'). Overrides session.timezone; empty keeps the deployment default (UTC when unset).", "example": "Europe/Stockholm" },
          "locale": { "type": "string", "description": "Page-visible BCP-47 locale (e.g. 'sv-SE'). Drives navigator.languages, Intl formatting and Accept-Language. Overrides session.locale; empty keeps the deployment default (en-US when unset).", "example": "sv-SE" },
          "mode": { "type": "string", "enum": ["hostile", "restricted"], "default": "hostile", "description": "hostile: pages are assumed malicious and load even with a broken certificate. restricted: pages with an untrusted certificate do not load, and allowed_sites can limit the session. Restricted sessions always start a new container." },
          "allowed_sites": { "type": "array", "maxItems": 50, "items": { "type": "string" }, "description": "Host names a restricted session may open, subdomains included. Applies to pages, not to the images, scripts, requests or frames they use. Requires mode restricted; the start URL must be on the list.", "example": ["example.com"] },
          "frame_rate": { "type": "integer", "minimum": 0, "maximum": 120, "default": 30, "description": "Capture framerate; 0 uses the default" },
          "bandwidth_kbps": { "type": "integer", "minimum": 0, "description": "Encoder bitrate cap in kbps; 0 derives it from the resolution" },
          "audio_enabled": { "type": "boolean", "default": true, "description": "Allow Opus audio capture; capture runs only while a viewer enables it" },
          "network_monitor": { "type": "boolean", "default": false, "description": "Stream CDP network events to the viewer" },
          "fingerprint": { "type": "string", "description": "Client fingerprint for rate limiting" }
        }
      },
      "CreateSessionResponse": {
        "type": "object",
        "properties": {
          "id": { "type": "string", "format": "uuid" },
          "session_token": { "type": "string", "description": "Control token for session-scoped API access" },
          "ws_url": { "type": "string", "example": "/ws/550e8400-e29b-41d4-a716-446655440000" },
          "transport": { "type": "string", "enum": ["isola"] },
          "expires_at": { "type": "string", "format": "date-time" },
          "max_expires_at": { "type": "string", "format": "date-time" },
          "status": { "type": "string" },
          "remaining_min": { "type": "integer" },
          "extend_available": { "type": "boolean" },
          "share_token": { "type": "string", "description": "Auto-generated share token (when requested)" }
        }
      },
      "PaginatedSessions": {
        "type": "object",
        "properties": {
          "sessions": { "type": "array", "items": { "$ref": "#/components/schemas/Session" } },
          "total": { "type": "integer", "description": "Total number of sessions for the user" },
          "limit": { "type": "integer", "description": "Page size" },
          "offset": { "type": "integer", "description": "Page offset" }
        }
      },
      "CreateShareResponse": {
        "type": "object",
        "properties": {
          "token": { "type": "string", "description": "Share token (32 hex characters)" },
          "share_url": { "type": "string", "example": "http://localhost/share/abc123..." }
        }
      },
      "ListSharesResponse": {
        "type": "object",
        "properties": {
          "shares": {
            "type": "array",
            "items": { "$ref": "#/components/schemas/ShareInfo" }
          }
        }
      },
      "ShareInfo": {
        "type": "object",
        "properties": {
          "token": { "type": "string" },
          "created_at": { "type": "string", "format": "date-time" },
          "expires_at": { "type": "string", "format": "date-time" },
          "share_url": { "type": "string" }
        }
      },
      "ResizeRequest": {
        "type": "object",
        "required": ["width", "height"],
        "properties": {
          "width": { "type": "integer", "minimum": 64, "example": 1280 },
          "height": { "type": "integer", "minimum": 64, "example": 720 }
        }
      },
      "ResizeResponse": {
        "type": "object",
        "properties": {
          "requested_width": { "type": "integer" },
          "requested_height": { "type": "integer" },
          "width": { "type": "integer", "description": "Effective width (may be clamped)" },
          "height": { "type": "integer", "description": "Effective height (may be clamped)" },
          "clamped": { "type": "boolean", "description": "Whether dimensions were clamped to session resolution" }
        }
      },
      "AudioToggleRequest": {
        "type": "object",
        "required": ["enabled"],
        "properties": {
          "enabled": { "type": "boolean", "description": "Turn Opus audio capture on or off" }
        }
      },
      "AudioToggleResponse": {
        "type": "object",
        "properties": {
          "audio_enabled": { "type": "boolean" }
        }
      },
      "SeedRequest": {
        "type": "object",
        "properties": {
          "cookies": {
            "type": "array",
            "maxItems": 50,
            "items": {
              "type": "object",
              "required": ["name", "value"],
              "properties": {
                "name": { "type": "string" },
                "value": { "type": "string" },
                "domain": { "type": "string", "description": "Defaults to the session target's host" },
                "url": { "type": "string", "description": "Alternative to domain; normalized to domain + path" },
                "path": { "type": "string", "default": "/" },
                "same_site": { "type": "string", "enum": ["strict", "lax", "none"] },
                "secure": { "type": "boolean" },
                "http_only": { "type": "boolean" },
                "expires": { "type": "integer", "format": "int64", "description": "Unix seconds; omit for a session cookie" }
              }
            }
          },
          "headers": {
            "type": "array",
            "maxItems": 20,
            "items": {
              "type": "object",
              "required": ["name", "value"],
              "properties": {
                "name": { "type": "string" },
                "value": { "type": "string" },
                "domains": { "type": "array", "items": { "type": "string" }, "description": "Host suffix allowlist; omit for the page's current host" }
              }
            }
          },
          "storage": {
            "type": "array",
            "maxItems": 10,
            "items": {
              "type": "object",
              "required": ["items"],
              "properties": {
                "kind": { "type": "string", "enum": ["local", "session"], "default": "local" },
                "origin": { "type": "string", "description": "Must equal the page's origin; omit to use the origin the page is on now" },
                "items": { "type": "object", "additionalProperties": { "type": "string" } }
              }
            }
          },
          "reload": { "type": "boolean", "description": "Reload the page after applying (discards in-page state)" }
        }
      },
      "SeedResponse": {
        "type": "object",
        "properties": {
          "cookies": { "type": "integer" },
          "headers": { "type": "integer" },
          "storage": { "type": "integer" },
          "reloaded": { "type": "boolean" }
        }
      },
      "ExtendSessionResponse": {
        "type": "object",
        "properties": {
          "status": { "type": "string" },
          "expires_at": { "type": "string", "format": "date-time" },
          "max_expires_at": { "type": "string", "format": "date-time" },
          "remaining_min": { "type": "integer" },
          "extend_available": { "type": "boolean" },
          "viewer_count": { "type": "integer" }
        }
      },
      "InvitedAgent": {
        "type": "object",
        "properties": {
          "state": { "type": "string", "enum": ["none", "invited", "connected"] },
          "act": { "type": "boolean", "description": "May click, type and open pages" },
          "paused": { "type": "boolean" },
          "ask": { "type": "string", "description": "Why the agent asks for control" },
          "help": { "type": "string", "description": "What the agent asks the person to do" },
          "last_tool": { "type": "string", "description": "Last MCP tool; waiting while the person uses the page" },
          "last_tool_at": { "type": "string", "format": "date-time" },
          "invite_expires_at": { "type": "string", "format": "date-time" }
        }
      },
      "ErrorResponse": {
        "type": "object",
        "properties": {
          "error": { "$ref": "#/components/schemas/APIError" }
        }
      },
      "APIError": {
        "type": "object",
        "properties": {
          "code": { "type": "string", "description": "Machine-readable error code", "example": "session_not_found" },
          "message": { "type": "string", "description": "Human-readable error description", "example": "Session not found" }
        }
      },
      "ConfigResponse": {
        "type": "object",
        "properties": {
          "resolution_visible": { "type": "boolean" },
          "resolutions": { "type": "array", "items": { "type": "object", "properties": { "value": { "type": "string" }, "label": { "type": "string" } } } },
          "browser_visible": { "type": "boolean" },
          "browsers": { "type": "array", "items": { "type": "object", "properties": { "value": { "type": "string" }, "label": { "type": "string" } } } },
          "default_browser": { "type": "string" },
          "transport_visible": { "type": "boolean" },
          "transports": { "type": "array", "items": { "type": "object", "properties": { "value": { "type": "string" }, "label": { "type": "string" } } } },
          "default_transport": { "type": "string" },
          "tor_exit_country": { "type": "string", "description": "Default Tor exit country/countries (ISO 3166-1 alpha-2, comma-separated) applied to tor-enabled sessions; omitted when unset." },
          "network_log_max_entries": { "type": "integer", "description": "Number of network requests retained by the session capture window; omitted when unset (default 1000)." },
          "capture_enabled": { "type": "boolean", "description": "Whether the viewer should offer resource recording (capture.enabled)." },
          "mcp_enabled": { "type": "boolean", "description": "Whether AI agents can reach this server over MCP, and so can be invited into a session." },
          "plugins": { "type": "array" }
        }
      },
      "CaptureStartResponse": {
        "type": "object",
        "properties": {
          "archive_id": { "type": "string", "description": "Archive identifier (equal to the session id)" },
          "archive_key": { "type": "string", "description": "Secret key for the archive. Store it; it is never returned again." },
          "started_at": { "type": "string", "format": "date-time" }
        }
      },
      "CaptureStopResponse": {
        "type": "object",
        "properties": {
          "items": { "type": "integer" },
          "bytes": { "type": "integer", "format": "int64" },
          "deduped": { "type": "integer", "format": "int64" },
          "complete": { "type": "boolean", "description": "False when the final pull could not complete (a tombstone marks the archive)" }
        }
      },
      "CaptureStatusResponse": {
        "type": "object",
        "properties": {
          "archive_id": { "type": "string" },
          "session_id": { "type": "string" },
          "recording": { "type": "boolean" },
          "items": { "type": "integer" },
          "bytes": { "type": "integer", "format": "int64" },
          "deduped": { "type": "integer", "format": "int64" },
          "truncated": { "type": "boolean", "description": "The record budget or the streamer's disk budget was exhausted" },
          "started_at": { "type": "string", "format": "date-time" }
        }
      },
      "CaptureItem": {
        "type": "object",
        "properties": {
          "id": { "type": "string" },
          "url": { "type": "string" },
          "final_url": { "type": "string" },
          "method": { "type": "string" },
          "status": { "type": "integer" },
          "mime": { "type": "string" },
          "type": { "type": "string", "description": "CDP resource type (Script, Stylesheet, XHR, ...)" },
          "size_wire": { "type": "integer", "format": "int64" },
          "size_decoded": { "type": "integer", "format": "int64" },
          "sha256": { "type": "string", "description": "Content hash of the decoded body; the blob key" },
          "sha1": { "type": "string", "description": "Display-only hash from the network panel" },
          "filename": { "type": "string", "description": "Host-recomputed download name (<host>_<sha256[:12]><ext>)" },
          "file": { "type": "string", "description": "Host-recomputed readable path inside the archive (files/<host>/<path>)" },
          "tab": { "type": "integer" },
          "origin_host": { "type": "string" },
          "ts_requested": { "type": "integer", "format": "int64" },
          "ts_finished": { "type": "integer", "format": "int64" },
          "ts_saved": { "type": "integer", "format": "int64" },
          "from_disk_cache": { "type": "boolean" },
          "from_service_worker": { "type": "boolean" },
          "state": { "type": "string", "enum": ["captured", "too_large", "missing_body", "excluded_type", "failed"] }
        }
      },
      "CaptureArchive": {
        "type": "object",
        "properties": {
          "schema_version": { "type": "integer" },
          "archive_id": { "type": "string" },
          "session_id": { "type": "string" },
          "target_url": { "type": "string" },
          "created_at": { "type": "string", "format": "date-time" },
          "ended_at": { "type": "string", "description": "RFC3339 timestamp, empty while recording" },
          "complete": { "type": "boolean" },
          "stop_reason": { "type": "string", "enum": ["", "viewer_stop", "session_end", "quota", "crash"] },
          "key_sha256": { "type": "string", "description": "sha256 of the archive key; the key itself is never stored" },
          "counts": { "type": "object", "additionalProperties": { "type": "integer", "format": "int64" } },
          "sizes": { "type": "object", "additionalProperties": { "type": "integer", "format": "int64" } },
          "items": { "type": "array", "items": { "$ref": "#/components/schemas/CaptureItem" } }
        }
      },
      "CaptureSummary": {
        "type": "object",
        "properties": {
          "archive_id": { "type": "string" },
          "session_id": { "type": "string" },
          "target_url": { "type": "string" },
          "created_at": { "type": "string", "format": "date-time" },
          "ended_at": { "type": "string", "format": "date-time" },
          "complete": { "type": "boolean" },
          "items": { "type": "integer" },
          "bytes": { "type": "integer", "format": "int64" }
        }
      },
      "CaptureListResponse": {
        "type": "object",
        "properties": {
          "captures": { "type": "array", "items": { "$ref": "#/components/schemas/CaptureSummary" } }
        }
      }
    }
  },
  "paths": {
    "/api/config": {
      "get": {
        "tags": ["Config"],
        "summary": "Get client configuration",
        "description": "Returns feature flags, available resolutions, browsers, transports, and plugin config. No authentication required.",
        "operationId": "getConfig",
        "responses": {
          "200": {
            "description": "Client configuration",
            "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ConfigResponse" } } }
          }
        }
      }
    },
    "/api/sessions": {
      "post": {
        "tags": ["Sessions"],
        "summary": "Create a browser session",
        "description": "Creates a new remote browser session. Returns immediately with status 'provisioning'. The session transitions to 'running' asynchronously.",
        "operationId": "createSession",
        "requestBody": {
          "required": true,
          "content": { "application/json": { "schema": { "$ref": "#/components/schemas/CreateSessionRequest" } } }
        },
        "responses": {
          "202": {
            "description": "Session creation accepted, provisioning in background",
            "content": { "application/json": { "schema": { "$ref": "#/components/schemas/CreateSessionResponse" } } }
          },
          "400": { "description": "Invalid request", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "429": { "description": "Rate limited or max sessions reached", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}": {
      "get": {
        "tags": ["Sessions"],
        "summary": "Get session details",
        "description": "Returns the session row, including the container address. Owner-only: X-Session-Token is required, and a share viewer uses GET /api/share/{token} instead. Create a share link with POST /api/sessions/{id}/shares.",
        "operationId": "getSession",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }
        ],
        "responses": {
          "200": { "description": "Session details", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/SessionWithMeta" } } } },
          "403": { "description": "Missing or wrong session token", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      },
      "delete": {
        "tags": ["Sessions"],
        "summary": "Delete a session",
        "description": "Terminates a browser session, stops the container, and cleans up all associated resources. Authenticate via X-Session-Token header.",
        "operationId": "deleteSession",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }
        ],
        "responses": {
          "200": { "description": "Session terminated", "content": { "application/json": { "schema": { "type": "object", "properties": { "status": { "type": "string", "example": "terminated" } } } } } },
          "403": { "description": "Session does not belong to you", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      },
      "patch": {
        "tags": ["Sessions"],
        "summary": "Extend session TTL",
        "description": "Adds time to a running session's expiry, up to the configured maximum. Requires owner authorization (X-Session-Token).",
        "operationId": "extendSession",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }
        ],
        "responses": {
          "200": { "description": "Session extended", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ExtendSessionResponse" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/resize": {
      "post": {
        "tags": ["Sessions"],
        "summary": "Resize remote browser viewport",
        "description": "Changes the capture resolution of a running Isola session. Dimensions are clamped to the session's launch resolution.",
        "operationId": "resizeSession",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }
        ],
        "requestBody": {
          "required": true,
          "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ResizeRequest" } } }
        },
        "responses": {
          "200": { "description": "Resize applied", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ResizeResponse" } } } },
          "400": { "description": "Invalid request or unsupported transport", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/audio": {
      "post": {
        "tags": ["Sessions"],
        "summary": "Toggle Opus audio capture",
        "description": "Turns audio capture on or off for a running Isola session. Audio packets arrive on the video socket as marker 0x03. Requires owner authorization (X-Session-Token).",
        "operationId": "toggleAudio",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }
        ],
        "requestBody": {
          "required": true,
          "content": { "application/json": { "schema": { "$ref": "#/components/schemas/AudioToggleRequest" } } }
        },
        "responses": {
          "200": { "description": "Audio state applied", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/AudioToggleResponse" } } } },
          "400": { "description": "Invalid request body", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found or not running", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/seed": {
      "post": {
        "tags": ["Sessions"],
        "summary": "Push custom data into the live page",
        "description": "Applies cookies, extra request headers and web storage to a running session over CDP. Cookies default to the session target's host and are set as domain cookies (so __Host-/__Secure- names are rejected); header domains gate inclusion against the current main-frame host, while the header set itself is tab-wide; storage needs the page to already be on that origin. Unknown fields are rejected. Values are never logged and never stored; the response carries counts only. Requires owner authorization (X-Session-Token).",
        "operationId": "applySessionSeed",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }
        ],
        "requestBody": {
          "required": true,
          "content": { "application/json": { "schema": { "$ref": "#/components/schemas/SeedRequest" } } }
        },
        "responses": {
          "200": { "description": "Applied", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/SeedResponse" } } } },
          "400": { "description": "Invalid seed payload (invalid_seed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "409": { "description": "Container not ready, or the page is not on the storage entry's origin (seed_origin_mismatch)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "413": { "description": "Body exceeds 64 KiB (payload_too_large)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "502": { "description": "The streamer could not apply it (seed_unavailable / seed_failed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "504": { "description": "The streamer did not answer within the 10 s budget (seed_timeout)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/screenshot.png": {
      "get": {
        "tags": ["Sessions"],
        "summary": "Take a picture of the active tab",
        "description": "A PNG of the visible part of the page, or of the whole page with full_page=1. A whole-page picture scrolls through the page first, so that content which loads on scroll is there, and then puts it back; it is at most 20000 pixels high. Never cached. Requires owner authorization (X-Session-Token).",
        "operationId": "getScreenshot",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" },
          { "name": "full_page", "in": "query", "schema": { "type": "string", "enum": ["0", "1"], "default": "0" }, "description": "Capture the whole page" }
        ],
        "responses": {
          "200": { "description": "PNG image", "headers": { "X-Isola-Screenshot-Note": { "schema": { "type": "string", "enum": ["cut", "inner_scroll"] }, "description": "Why a whole-page picture is incomplete: the page is higher than the limit, or it scrolls inside one of its elements" } }, "content": { "image/png": { "schema": { "type": "string", "format": "binary" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found or no longer active", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "409": { "description": "Session container is not ready (session is still starting)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "502": { "description": "The sandbox could not take the picture (screenshot_failed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/graph.png": {
      "get": {
        "tags": ["Sessions"],
        "summary": "Render the captured network as a resource-graph PNG",
        "description": "Renders the session's network log as a PNG: hosts, resource-type groups and files, laid out left-to-right (or top-to-bottom). The image is produced by the streamer, which holds the capture, and is never cached. Every option is validated before proxying; renders are limited to 1 in flight per session (429) and 45 seconds (504). Requires owner authorization (X-Session-Token).",
        "operationId": "getResourceGraph",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" },
          { "name": "theme", "in": "query", "schema": { "type": "string", "enum": ["dark", "light"], "default": "dark" }, "description": "Image theme" },
          { "name": "direction", "in": "query", "schema": { "type": "string", "enum": ["horizontal", "vertical"], "default": "horizontal" }, "description": "Flow direction" },
          { "name": "expand", "in": "query", "schema": { "type": "string", "enum": ["origin", "all", "collapsed"], "default": "origin" }, "description": "origin = the opened host's type groups, all = every group and resource, collapsed = hosts only" },
          { "name": "type", "in": "query", "schema": { "type": "string" }, "description": "Comma-separated resource types to keep: document,script,stylesheet,image,font,xhr,media,other" },
          { "name": "failed", "in": "query", "schema": { "type": "string", "enum": ["0", "1"] }, "description": "Draw only failed requests" },
          { "name": "scale", "in": "query", "schema": { "type": "integer", "minimum": 1, "maximum": 4, "default": 2 }, "description": "Raster scale" },
          { "name": "width", "in": "query", "schema": { "type": "integer", "minimum": 320, "maximum": 8000, "default": 1400 }, "description": "Frame the image is fitted into (multiplied by scale) and where long sibling runs wrap" },
          { "name": "height", "in": "query", "schema": { "type": "integer", "minimum": 320, "maximum": 8000, "default": 900 }, "description": "Frame the image is fitted into (multiplied by scale) and where long sibling runs wrap" },
          { "name": "origin", "in": "query", "schema": { "type": "string" }, "description": "Override the host the graph starts from" },
          { "name": "caption", "in": "query", "schema": { "type": "string", "enum": ["0", "1"], "default": "1" }, "description": "Draw the provenance caption (origin, counts, theme, UTC time)" }
        ],
        "responses": {
          "200": { "description": "PNG image", "content": { "image/png": { "schema": { "type": "string", "format": "binary" } } } },
          "400": { "description": "Invalid graph options", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found or no longer active", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "409": { "description": "Session container is not ready (session is still starting)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "429": { "description": "A graph render is already running for this session (graph_render_busy)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "502": { "description": "Render failed or the image exceeded the output limit (graph_render_failed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "504": { "description": "Render timed out (graph_render_timeout)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/intel": {
      "get": {
        "tags": ["Sessions"],
        "summary": "Recon intelligence for a host captured in the session",
        "description": "Proxies the streamer's /intel endpoint: passive DNS enrichment (resolved IPs, PTR, ASN/org/country, CNAME chain) and, when checks are named, active probes from inside the sandbox (robots.txt, security.txt, sitemap.xml, well-known change-password, favicon hashes). Nothing runs until this call names a host, each check is a single bounded request to that host, and no third-party provider is ever contacted. Disabled when ISOLA_INTEL_ENABLED=false. Requires owner authorization (X-Session-Token).",
        "operationId": "getSessionIntel",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" },
          { "name": "host", "in": "query", "schema": { "type": "string" }, "description": "Bare hostname to enrich or probe (required unless ips is given)" },
          { "name": "ips", "in": "query", "schema": { "type": "string" }, "description": "Comma-separated IP addresses to enrich instead of resolving host" },
          { "name": "mode", "in": "query", "schema": { "type": "string", "enum": ["dns", "probe", "all"] }, "description": "dns = passive only; probe = active checks; all = both. Inferred when omitted." },
          { "name": "checks", "in": "query", "schema": { "type": "string" }, "description": "Comma list or 'all': robots, sitemap, securitytxt, wellknown, favicon. Default robots,securitytxt,sitemap." }
        ],
        "responses": {
          "200": { "description": "DNS and/or probe results", "content": { "application/json": { "schema": { "type": "object", "properties": { "host": { "type": "string" }, "dns": { "type": "object" }, "probes": { "type": "object" }, "generated_at": { "type": "integer" } } } } } },
          "400": { "description": "Invalid query or a non-public probe target (invalid_intel_query)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "403": { "description": "Not authorized, or recon is disabled by the operator", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found or no longer active", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "409": { "description": "Session container is not ready", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "502": { "description": "The streamer could not be reached (intel_failed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "504": { "description": "The recon request timed out (intel_failed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/network": {
      "get": {
        "tags": ["Sessions"],
        "summary": "Read the session's captured network log",
        "description": "Returns the network entries captured for the session — one object per request with method, status, type, headers, the CDP TLS verdict (tls.security_state), redirect chain, tracker/beacon labels, origin_host and third_party. This is the REST twin of the MCP get_network tool: same document, same filters. Filters are optional and are applied server-side; an unfiltered dump is the streamer's document passed through unchanged. The reply is buffered and capped at 8 MiB: a larger log is answered 502 rather than a truncated 200. Requires owner authorization (X-Session-Token).",
        "operationId": "getSessionNetwork",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" },
          { "name": "type", "in": "query", "schema": { "type": "string" }, "description": "Only entries of this resource type, e.g. Document or Script (case-insensitive)" },
          { "name": "host_contains", "in": "query", "schema": { "type": "string" }, "description": "Only entries whose hostname contains this substring; a path or query does not match here (use url_contains)" },
          { "name": "url_contains", "in": "query", "schema": { "type": "string" }, "description": "Only entries whose full URL contains this substring" },
          { "name": "limit", "in": "query", "schema": { "type": "integer", "minimum": 1, "maximum": 1000 }, "description": "Maximum entries to return after filtering" }
        ],
        "responses": {
          "200": { "description": "Filtered network entries plus a count", "content": { "application/json": { "schema": { "type": "object", "properties": { "entries": { "type": "array", "items": { "type": "object" } }, "count": { "type": "integer" } } } } } },
          "400": { "description": "Invalid query (invalid_network_query)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found or no longer active", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "409": { "description": "Session container is not ready", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "502": { "description": "The streamer could not be reached, the dump exceeded 8 MiB, or filtering failed (network_failed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "504": { "description": "The streamer did not answer within 15 s (network_failed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/shares": {
      "get": {
        "tags": ["Shares"],
        "summary": "List share tokens for a session",
        "description": "Returns all active share tokens for a session. Requires owner authorization (X-Session-Token).",
        "operationId": "listShares",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }
        ],
        "responses": {
          "200": { "description": "List of share tokens", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ListSharesResponse" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      },
      "post": {
        "tags": ["Shares"],
        "summary": "Create a share token",
        "description": "Generates a new view-only share link for a running session. The share token expires with the session. Requires owner authorization (X-Session-Token).",
        "operationId": "createShare",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }
        ],
        "responses": {
          "201": { "description": "Share token created", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/CreateShareResponse" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found or not running", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/shares/{token}": {
      "delete": {
        "tags": ["Shares"],
        "summary": "Revoke a share token",
        "description": "Deletes a specific share token, immediately invalidating the share link. Requires owner authorization (X-Session-Token).",
        "operationId": "revokeShare",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" },
          { "name": "token", "in": "path", "required": true, "schema": { "type": "string" }, "description": "Share token to revoke" }
        ],
        "responses": {
          "200": { "description": "Share revoked", "content": { "application/json": { "schema": { "type": "object", "properties": { "status": { "type": "string", "example": "revoked" } } } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found, or the link belongs to another session", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/share/{token}": {
      "get": {
        "tags": ["Shares"],
        "summary": "Resolve a share token",
        "description": "Looks up a share token and returns view-only session information. No authentication required.",
        "operationId": "resolveShare",
        "parameters": [
          { "name": "token", "in": "path", "required": true, "schema": { "type": "string" }, "description": "Share token (32 hex characters)" }
        ],
        "responses": {
          "200": {
            "description": "Share resolved",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "properties": {
                    "id": { "type": "string", "format": "uuid" },
                    "target_url": { "type": "string" },
                    "vnc_password": { "type": "string", "description": "Legacy field; always empty for Isola sessions" },
                    "status": { "type": "string" },
                    "expires_at": { "type": "string", "format": "date-time" },
                    "transport": { "type": "string", "enum": ["isola"] }
                  }
                }
              }
            }
          },
          "404": { "description": "Share link expired or invalid", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "410": { "description": "Session no longer active", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/handover/{token}": {
      "parameters": [
        { "name": "token", "in": "path", "required": true, "schema": { "type": "string" }, "description": "Handover token (32 hex characters)" },
        { "name": "X-Handover-Key", "in": "header", "required": true, "schema": { "type": "string", "pattern": "^[0-9a-f]{32}$" }, "description": "Random key made up by the browser that opens the link; the first one owns it" }
      ],
      "get": {
        "tags": ["Shares"],
        "summary": "Read a handover",
        "description": "What an agent asked a person to do, and in which session. The token comes from the MCP tool request_human. The key also authorizes the session WebSocket (handover_token) while the status is waiting.",
        "operationId": "getHandover",
        "parameters": [
          { "name": "version", "in": "query", "schema": { "type": "string" }, "description": "Last version seen; the answer then waits up to 20 seconds for a change" }
        ],
        "responses": {
          "200": {
            "description": "The latest request behind this link",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "properties": {
                    "id": { "type": "string", "format": "uuid" },
                    "instruction": { "type": "string" },
                    "check": { "type": "boolean", "description": "Only a captcha or similar: password and card fields are locked" },
                    "status": { "type": "string", "enum": ["waiting", "done", "failed"] },
                    "rev": { "type": "integer", "description": "Counts the requests shown behind this link" },
                    "agent_stalled": { "type": "boolean", "description": "Finished, but the agent has not been seen for a minute" },
                    "version": { "type": "string", "description": "Pass it back as ?version= to wait for a change" },
                    "allowed_sites": { "type": "array", "items": { "type": "string" }, "nullable": true },
                    "expires_at": { "type": "string", "format": "date-time", "nullable": true }
                  }
                }
              }
            }
          },
          "404": { "description": "Handover answered already, or link replaced or invalid", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "409": { "description": "Another browser owns the link (handover_claimed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "410": { "description": "Session no longer active", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      },
      "post": {
        "tags": ["Shares"],
        "summary": "Finish a handover",
        "description": "Records the person's answer and gives the browser back to the agent.",
        "operationId": "finishHandover",
        "requestBody": { "required": true, "content": { "application/json": { "schema": { "type": "object", "required": ["status"], "properties": { "status": { "type": "string", "enum": ["done", "failed"] } } } } } },
        "responses": {
          "200": { "description": "Handover finished", "content": { "application/json": { "schema": { "type": "object", "properties": { "status": { "type": "string", "enum": ["done", "failed"] } } } } } },
          "400": { "description": "Status is not done or failed", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Handover answered already, or link replaced or invalid", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "409": { "description": "Another browser owns the link (handover_claimed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "410": { "description": "Session no longer active", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/handover/{token}/claim": {
      "parameters": [
        { "name": "token", "in": "path", "required": true, "schema": { "type": "string" }, "description": "Handover token (32 hex characters)" },
        { "name": "X-Handover-Key", "in": "header", "required": true, "schema": { "type": "string", "pattern": "^[0-9a-f]{32}$" }, "description": "Random key made up by the browser that opens the link; the first one owns it" }
      ],
      "post": {
        "tags": ["Shares"],
        "summary": "Tie a handover link to this browser",
        "description": "The first key to arrive owns the link. Repeating the call with the same key is allowed.",
        "operationId": "claimHandover",
        "responses": {
          "200": {
            "description": "The link belongs to this key",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "properties": {
                    "id": { "type": "string", "format": "uuid" },
                    "instruction": { "type": "string" },
                    "check": { "type": "boolean", "description": "Only a captcha or similar: password and card fields are locked" },
                    "status": { "type": "string", "enum": ["waiting", "done", "failed"] },
                    "rev": { "type": "integer", "description": "Counts the requests shown behind this link" },
                    "agent_stalled": { "type": "boolean", "description": "Finished, but the agent has not been seen for a minute" },
                    "version": { "type": "string", "description": "Pass it back as ?version= to wait for a change" },
                    "allowed_sites": { "type": "array", "items": { "type": "string" }, "nullable": true },
                    "expires_at": { "type": "string", "format": "date-time", "nullable": true }
                  }
                }
              }
            }
          },
          "400": { "description": "The key is not 32 lowercase hex characters", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Handover answered already, or link replaced or invalid", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "409": { "description": "Another browser owns the link (handover_claimed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "410": { "description": "Session no longer active", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/agent/invite": {
      "parameters": [{ "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }],
      "post": {
        "tags": ["Agent"],
        "summary": "Invite an AI agent",
        "description": "Creates a code that an agent redeems once, within 5 minutes, with the MCP tool attach_session. It replaces an unused one.",
        "operationId": "inviteAgent",
        "security": [{ "sessionToken": [] }],
        "requestBody": { "required": true, "content": { "application/json": { "schema": { "type": "object", "properties": { "act": { "type": "boolean", "default": false, "description": "Also click, type and open pages" } } } } } },
        "responses": {
          "200": { "description": "Invite created", "content": { "application/json": { "schema": { "type": "object", "properties": { "code": { "type": "string", "example": "K7QM-42XD" }, "expires_at": { "type": "string", "format": "date-time" } } } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found or not running", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "409": { "description": "MCP is off (mcp_disabled) or an agent is already in the session (agent_connected)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/agent": {
      "parameters": [{ "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }],
      "get": {
        "tags": ["Agent"],
        "summary": "Read the invited agent",
        "description": "Rights, last action and open requests of the agent the owner invited.",
        "operationId": "getAgent",
        "security": [{ "sessionToken": [] }],
        "responses": {
          "200": { "description": "The agent as it is now", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/InvitedAgent" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found or not running", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      },
      "patch": {
        "tags": ["Agent"],
        "summary": "Pause the agent or change its rights",
        "description": "Setting act also answers an open request for control.",
        "operationId": "updateAgent",
        "security": [{ "sessionToken": [] }],
        "requestBody": { "required": true, "content": { "application/json": { "schema": { "type": "object", "properties": { "paused": { "type": "boolean" }, "act": { "type": "boolean" } } } } } },
        "responses": {
          "200": { "description": "The agent as it is now", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/InvitedAgent" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not running, or no agent in it (no_agent)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      },
      "delete": {
        "tags": ["Agent"],
        "summary": "Remove the agent",
        "description": "Ends the agent's access, or cancels an unused invite.",
        "operationId": "removeAgent",
        "security": [{ "sessionToken": [] }],
        "responses": {
          "200": { "description": "The agent as it is now", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/InvitedAgent" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found or not running", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/agent/help": {
      "parameters": [{ "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }],
      "post": {
        "tags": ["Agent"],
        "summary": "Answer the agent's request for help",
        "description": "The person did, or could not do, what the agent asked for with request_human.",
        "operationId": "finishAgentHelp",
        "security": [{ "sessionToken": [] }],
        "requestBody": { "required": true, "content": { "application/json": { "schema": { "type": "object", "required": ["status"], "properties": { "status": { "type": "string", "enum": ["done", "failed"] } } } } } },
        "responses": {
          "200": { "description": "The agent as it is now", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/InvitedAgent" } } } },
          "400": { "description": "Status is not done or failed", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "403": { "description": "Not authorized", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not running, or no open request", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/capture/start": {
      "post": {
        "tags": ["Capture"],
        "summary": "Start recording downloaded resources",
        "description": "Starts resource capture in the sandbox and creates a host archive under the configured capture directory. Returns the archive key exactly once; store it, because only its sha256 is persisted. Requires owner authorization (X-Session-Token).",
        "operationId": "startCapture",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }
        ],
        "responses": {
          "200": { "description": "Recording started", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/CaptureStartResponse" } } } },
          "403": { "description": "Not authorized, or resource capture is disabled", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found or not running", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "409": { "description": "Container not ready, or a capture is already recording", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "502": { "description": "The streamer could not be reached (capture_failed)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/capture/stop": {
      "post": {
        "tags": ["Capture"],
        "summary": "Stop recording and finalize the archive",
        "description": "Stops the sandbox capture, performs one final pull and marks the archive complete. Idempotent: a second stop returns the stored totals. Requires owner authorization (X-Session-Token).",
        "operationId": "stopCapture",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }
        ],
        "responses": {
          "200": { "description": "Recording stopped", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/CaptureStopResponse" } } } },
          "403": { "description": "Not authorized, or resource capture is disabled", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found or not running", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "409": { "description": "No capture is recording (capture_not_recording)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "502": { "description": "The final pull failed (capture_failed); the archive is marked with a tombstone", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/sessions/{id}/capture": {
      "get": {
        "tags": ["Capture"],
        "summary": "Live capture status",
        "description": "Returns the recording state and totals for a session, or 404 when it was never recorded. Requires owner authorization (X-Session-Token).",
        "operationId": "getCaptureStatus",
        "security": [{ "sessionToken": [] }],
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string", "format": "uuid" }, "description": "Session ID" }
        ],
        "responses": {
          "200": { "description": "Capture status", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/CaptureStatusResponse" } } } },
          "403": { "description": "Not authorized, or resource capture is disabled", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Session not found, not running, or never recorded (archive_not_found)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/captures": {
      "get": {
        "tags": ["Capture"],
        "summary": "List resource archives",
        "description": "Operator listing of every archive on the host, newest first. Uses the same bearer posture as session creation: when api.token is configured, Authorization: Bearer is required.",
        "operationId": "listCaptures",
        "security": [{}, { "archiveKey": [] }],
        "responses": {
          "200": { "description": "Archive summaries", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/CaptureListResponse" } } } },
          "401": { "description": "Operator bearer token missing or invalid", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "403": { "description": "Resource capture is disabled", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/captures/{archiveID}": {
      "get": {
        "tags": ["Capture"],
        "summary": "Get an archive's metadata",
        "description": "Returns meta.json for one archive, including every captured item. Authorized by the archive key (Authorization: Bearer <archive_key>).",
        "operationId": "getCaptureArchive",
        "security": [{ "archiveKey": [] }],
        "parameters": [
          { "name": "archiveID", "in": "path", "required": true, "schema": { "type": "string" }, "description": "Archive ID (the session ID)" }
        ],
        "responses": {
          "200": { "description": "Archive metadata with items", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/CaptureArchive" } } } },
          "403": { "description": "Missing or invalid archive key (archive_key_invalid)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Archive not found (archive_not_found)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      },
      "delete": {
        "tags": ["Capture"],
        "summary": "Delete an archive",
        "description": "Removes the archive directory. Authorized by the archive key or the operator bearer token.",
        "operationId": "deleteCaptureArchive",
        "security": [{ "archiveKey": [] }],
        "parameters": [
          { "name": "archiveID", "in": "path", "required": true, "schema": { "type": "string" }, "description": "Archive ID (the session ID)" }
        ],
        "responses": {
          "200": { "description": "Archive deleted", "content": { "application/json": { "schema": { "type": "object", "properties": { "status": { "type": "string", "example": "deleted" } } } } } },
          "403": { "description": "Missing or invalid archive key (archive_key_invalid)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Archive not found (archive_not_found)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/captures/{archiveID}/blobs/{sha256}": {
      "get": {
        "tags": ["Capture"],
        "summary": "Download one archived resource body",
        "description": "Serves the decoded response body. Content-Type comes from the archive metadata, the response is an attachment, nosniff and never cached. Authorized by the archive key.",
        "operationId": "getCaptureBlob",
        "security": [{ "archiveKey": [] }],
        "parameters": [
          { "name": "archiveID", "in": "path", "required": true, "schema": { "type": "string" }, "description": "Archive ID (the session ID)" },
          { "name": "sha256", "in": "path", "required": true, "schema": { "type": "string", "pattern": "^[0-9a-f]{64}$" }, "description": "Blob content hash" }
        ],
        "responses": {
          "200": { "description": "Resource body", "content": { "application/octet-stream": { "schema": { "type": "string", "format": "binary" } } } },
          "403": { "description": "Missing or invalid archive key (archive_key_invalid)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Archive or blob not found (blob_not_found)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/captures/{archiveID}/files/{path}": {
      "get": {
        "tags": ["Capture"],
        "summary": "Download one archived resource by its readable path",
        "description": "Serves the decoded response body stored at files/<host>/<path>. Content-Type comes from the archive metadata, the response is an attachment, nosniff and never cached. Authorized by the archive key. Paths outside files/ are rejected.",
        "operationId": "getCaptureFile",
        "security": [{ "archiveKey": [] }],
        "parameters": [
          { "name": "archiveID", "in": "path", "required": true, "schema": { "type": "string" }, "description": "Archive ID (the session ID)" },
          { "name": "path", "in": "path", "required": true, "schema": { "type": "string" }, "description": "Readable path as recorded in the item's file field (files/<host>/<path>)" }
        ],
        "responses": {
          "200": { "description": "Resource body", "content": { "application/octet-stream": { "schema": { "type": "string", "format": "binary" } } } },
          "400": { "description": "Path outside files/ or malformed (invalid_path)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "403": { "description": "Missing or invalid archive key (archive_key_invalid)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Archive or file not found (blob_not_found)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/captures/{archiveID}/download": {
      "get": {
        "tags": ["Capture"],
        "summary": "Download an archive as a zip",
        "description": "Streams a zip containing meta.json and every captured blob. Authorized by the archive key.",
        "operationId": "downloadCaptureArchive",
        "security": [{ "archiveKey": [] }],
        "parameters": [
          { "name": "archiveID", "in": "path", "required": true, "schema": { "type": "string" }, "description": "Archive ID (the session ID)" }
        ],
        "responses": {
          "200": { "description": "Zip archive", "content": { "application/zip": { "schema": { "type": "string", "format": "binary" } } } },
          "403": { "description": "Missing or invalid archive key (archive_key_invalid)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } },
          "404": { "description": "Archive not found (archive_not_found)", "content": { "application/json": { "schema": { "$ref": "#/components/schemas/ErrorResponse" } } } }
        }
      }
    },
    "/api/openapi.json": {
      "get": {
        "tags": ["Config"],
        "summary": "OpenAPI specification",
        "description": "Returns the OpenAPI 3.0 specification for this API. No authentication required.",
        "operationId": "getOpenAPISpec",
        "responses": {
          "200": { "description": "OpenAPI 3.0 specification", "content": { "application/json": {} } }
        }
      }
    }
  }
}`)
