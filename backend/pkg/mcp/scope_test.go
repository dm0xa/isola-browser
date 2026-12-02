package mcp

import (
	"bytes"
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/dm0xa/isola-browser/backend/pkg/api"
	"github.com/dm0xa/isola-browser/backend/pkg/config"
	"github.com/dm0xa/isola-browser/backend/pkg/models"
	"github.com/dm0xa/isola-browser/backend/pkg/orchestrator"
	"github.com/dm0xa/isola-browser/backend/pkg/store"
)

const (
	tokenA = "scope-test-token-A-at-least-32-characters!"
	tokenB = "scope-test-token-B-at-least-32-characters!"
)

// scopeHarness mounts MCP with two tokens over a fake streamer and one running
// session. owner is who the session belongs to ("" = a viewer session nobody
// handed to MCP).
func scopeHarness(t *testing.T, owner string) (url, sessionID string, cache *store.MemCache) {
	t.Helper()
	streamer, _ := newFakeStreamer()
	t.Cleanup(streamer.Close)

	st := store.NewMemStore()
	t.Cleanup(func() { st.Close() })
	cache = store.NewMemCache()
	orch, err := orchestrator.New("unix:///nonexistent/docker.sock")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		MCPEnabled: true, MCPTokens: []string{tokenA, tokenB},
		BrowserType: "chromium", Browsers: map[string]config.BrowserEntry{"chromium": {Enabled: true}},
	}
	sessionID = uuid.New().String()
	sid, _ := uuid.Parse(sessionID)
	if err := st.CreateSession(context.Background(), &models.Session{ID: sid, Status: models.SessionStatusRunning, TargetURL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_ = cache.Set(ctx, sessionAddrKey(sessionID), strings.TrimPrefix(streamer.URL, "http://"), time.Hour)
	_ = cache.Set(ctx, controlTokenKey(sessionID), "viewer-control-token", time.Hour)
	if owner != "" {
		_ = cache.Set(ctx, mcpOwnerKey(sessionID), tokenFingerprint(owner), 0)
	}

	r := chi.NewRouter()
	Mount(r, cfg, Deps{API: api.New(st, cache, orch, cfg), Store: st, Cache: cache, Cfg: cfg})
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv.URL + "/mcp", sessionID, cache
}

func TestMCPTokenReachesOnlyItsSessions(t *testing.T) {
	url, sid, _ := scopeHarness(t, tokenA)

	a := connectTestMCP(t, url, tokenA)
	defer a.Close()
	callToolText(t, a, "snapshot", map[string]any{"session_id": sid})

	// Every tool that takes a session_id must refuse a session this token does
	// not own; close_session used to skip the check and end it.
	b := connectTestMCP(t, url, tokenB)
	defer b.Close()
	for _, tool := range []string{
		"navigate", "set_session_data", "inspect_session", "snapshot", "screenshot", "click", "type",
		"press_key", "scroll", "wait_for", "history", "tabs", "get_network", "get_headers", "get_posture",
		"get_redirects", "get_trackers", "host_intel", "probe_host", "resource_graph", "get_links", "close_session",
	} {
		args := map[string]any{"session_id": sid}
		switch tool {
		case "click":
			args["ref"] = "e1"
		case "navigate":
			args["url"] = "https://example.com/"
		case "type":
			args["text"] = "x"
		case "press_key":
			args["key"] = "Enter"
		case "wait_for":
			args["text"] = "x"
		case "history":
			args["action"] = "back"
		}
		if msg := callToolError(t, b, tool, args); msg != "session not found" {
			t.Fatalf("%s with another token: %q, want the same answer as a missing session", tool, msg)
		}
	}
}

func TestViewerSessionNeedsAttach(t *testing.T) {
	url, sid, _ := scopeHarness(t, "")
	c := connectTestMCP(t, url, tokenA)
	defer c.Close()

	if msg := callToolError(t, c, "snapshot", map[string]any{"session_id": sid}); msg != "session not found" {
		t.Fatalf("a viewer session must be out of reach before attach: %q", msg)
	}
	if msg := callToolError(t, c, "attach_session", map[string]any{"session_id": sid, "session_token": "wrong"}); !strings.Contains(msg, "does not match") {
		t.Fatalf("attach with a wrong token: %q", msg)
	}
	callToolText(t, c, "attach_session", map[string]any{"session_id": sid, "session_token": "viewer-control-token"})
	callToolText(t, c, "snapshot", map[string]any{"session_id": sid})

	// Attaching hands the session to this token only.
	other := connectTestMCP(t, url, tokenB)
	defer other.Close()
	if msg := callToolError(t, other, "snapshot", map[string]any{"session_id": sid}); msg != "session not found" {
		t.Fatalf("another token after attach: %q", msg)
	}
}

func TestAuditLogsToolCallsWithoutSecrets(t *testing.T) {
	var buf bytes.Buffer
	prev := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = prev })

	url, sid, _ := scopeHarness(t, tokenA)
	c := connectTestMCP(t, url, tokenA)
	defer c.Close()
	callToolText(t, c, "type", map[string]any{"session_id": sid, "ref": "e1", "text": "hunter2-secret"})
	callToolError(t, c, "click", map[string]any{"session_id": sid, "ref": "e999"})

	out := buf.String()
	for _, want := range []string{`"event_type":"mcp.tool_call"`, `"tool":"type"`, `"session_id":"` + sid + `"`, `"ref":"e1"`, `"caller":"` + tokenFingerprint(tokenA) + `"`, `"tool":"click"`, `"tool_error":`} {
		if !strings.Contains(out, want) {
			t.Fatalf("audit log missing %s:\n%s", want, out)
		}
	}
	for _, secret := range []string{"hunter2-secret", tokenA} {
		if strings.Contains(out, secret) {
			t.Fatalf("audit log leaked %q", secret)
		}
	}
}

func TestNavigationURLChecks(t *testing.T) {
	s := &Service{deps: Deps{Cfg: &config.Config{}}}
	for _, bad := range []string{"http://169.254.169.254/latest/meta-data/", "10.0.0.5", "http://127.0.0.1:8080/", "file:///etc/passwd", "javascript:alert(1)"} {
		if _, err := s.checkNavigationURL(bad); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
	got, err := s.checkNavigationURL("93.184.216.34/page")
	if err != nil || got != "https://93.184.216.34/page" {
		t.Fatalf("scheme-less public address: %q %v", got, err)
	}
}
