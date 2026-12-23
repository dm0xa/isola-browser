package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dm0xa/isola-browser/backend/pkg/api"
	"github.com/dm0xa/isola-browser/backend/pkg/config"
	"github.com/dm0xa/isola-browser/backend/pkg/models"
	"github.com/dm0xa/isola-browser/backend/pkg/orchestrator"
	"github.com/dm0xa/isola-browser/backend/pkg/store"
)

type streamerHits struct {
	mu   sync.Mutex
	path map[string]int
}

func (h *streamerHits) inc(path string) {
	h.mu.Lock()
	h.path[path]++
	h.mu.Unlock()
}

func (h *streamerHits) count(path string) int {
	h.mu.Lock()
	n := h.path[path]
	h.mu.Unlock()
	return n
}

func newFakeStreamer() (*httptest.Server, *streamerHits) {
	hits := &streamerHits{path: map[string]int{}}
	mux := http.NewServeMux()
	record := func(path string, w http.ResponseWriter, body any) {
		hits.inc(path)
		w.Header().Set("Content-Type", "application/json")
		if body == nil {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("ok"))
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}
	mux.HandleFunc("/navigate", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		record("/navigate", w, nil)
	})
	mux.HandleFunc("/seed", func(w http.ResponseWriter, r *http.Request) {
		var seed models.SessionSeed
		if err := json.NewDecoder(r.Body).Decode(&seed); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		// A cookie with no url is rejected unless the tool bound it to the
		// session target — the streamer has no launch URL of its own.
		if len(seed.Cookies) > 0 && seed.Cookies[0].URL == "" {
			http.Error(w, "cookies[0]: domain or url is required", http.StatusBadRequest)
			return
		}
		record("/seed", w, map[string]any{
			"cookies": len(seed.Cookies), "headers": len(seed.Headers),
			"storage": len(seed.Storage), "reloaded": seed.Reload,
		})
	})
	mux.HandleFunc("/snapshot", func(w http.ResponseWriter, r *http.Request) {
		record("/snapshot", w, map[string]any{
			"nodes": []map[string]any{
				{"ref": "e1", "role": "link", "name": "Example", "x": 10, "y": 20, "w": 100, "h": 30},
			},
		})
	})
	mux.HandleFunc("/screenshot", func(w http.ResponseWriter, r *http.Request) {
		record("/screenshot", w, map[string]any{
			"format": "png", "mime": "image/png", "width": 1280, "height": 720,
			"data_base64": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
		})
	})
	mux.HandleFunc("/click", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Ref string `json:"ref"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Ref == "e999" {
			http.Error(w, "unknown ref", http.StatusBadRequest)
			return
		}
		record("/click", w, nil)
	})
	mux.HandleFunc("/key", func(w http.ResponseWriter, r *http.Request) {
		record("/key", w, nil)
	})
	mux.HandleFunc("/scroll", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			DY int `json:"dy"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.DY != 600 {
			http.Error(w, "dy", http.StatusBadRequest)
			return
		}
		record("/scroll", w, nil)
	})
	mux.HandleFunc("/tabs", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			record("/tabs:post", w, nil)
			return
		}
		record("/tabs", w, map[string]any{"tabs": []map[string]any{
			{"id": 1, "url": "https://example.com/page", "title": "Example Page", "active": true},
			{"id": 2, "url": "https://example.com/other", "title": "Other"},
		}})
	})
	mux.HandleFunc("/text", func(w http.ResponseWriter, r *http.Request) {
		record("/text", w, map[string]any{"url": "https://example.com/page", "title": "Example Page", "text": "# Hello", "total": 7})
	})
	mux.HandleFunc("/fill", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Fields []struct{ Ref, Value string } `json:"fields"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		results := []map[string]any{}
		for _, f := range body.Fields {
			results = append(results, map[string]any{"ref": f.Ref, "field": map[string]any{"value": f.Value, "length": len(f.Value)}})
		}
		record("/fill", w, map[string]any{"results": results, "report": map[string]any{"changed": true}})
	})
	mux.HandleFunc("/hover", func(w http.ResponseWriter, r *http.Request) {
		record("/hover", w, map[string]any{"changed": false})
	})
	mux.HandleFunc("/type", func(w http.ResponseWriter, r *http.Request) {
		record("/type", w, nil)
	})
	mux.HandleFunc("/network", func(w http.ResponseWriter, r *http.Request) {
		record("/network", w, map[string]any{
			"entries": []map[string]any{
				{"id": "t:1", "url": "https://example.com/full-path-unclipped", "method": "GET", "status": 200, "protocol": "h2", "connection_id": 7, "type": "Document", "tls": map[string]any{"protocol": "TLS 1.3", "issuer": "Test CA"}, "headers": map[string]string{"strict-transport-security": "max-age=31536000", "server": "nginx"}, "posture": map[string]any{"score": 1, "total": 7, "grade": "D"}, "redirects": []map[string]any{{"status": 301, "from": "http://example.com/", "to": "https://example.com/"}}},
				{"id": "t:2", "url": "https://cdn.other.example/app.js", "method": "GET", "status": 200, "type": "Script", "third_party": true, "tracker": "Example Tracker", "bytes": 2048, "ttfb_ms": 55},
			},
		})
	})
	mux.HandleFunc("/posture", func(w http.ResponseWriter, r *http.Request) {
		record("/posture", w, map[string]any{
			"total": 1,
			"entries": []map[string]any{
				{"id": "t:1", "url": "https://example.com/", "status": 200, "tab": 1, "posture": map[string]any{"score": 4, "total": 7, "grade": "C", "checks": []map[string]any{{"name": "hsts", "present": true}}}, "tls": map[string]any{"protocol": "TLS 1.3"}},
			},
		})
	})
	mux.HandleFunc("/trackers", func(w http.ResponseWriter, r *http.Request) {
		record("/trackers", w, map[string]any{
			"origin": "example.com", "requests": 2, "third_party_hosts": 1, "beacons": 1,
			"trackers":            []map[string]any{{"host": "www.google-analytics.com", "domain": "google-analytics.com", "requests": 1, "tracker": "Google Analytics"}},
			"third_party":         []map[string]any{{"host": "cdn.other.example", "domain": "other.example", "requests": 1}},
			"cookie_fingerprints": []map[string]any{{"name": "_ga", "domain": "example.com", "product": "Google Analytics"}},
		})
	})
	mux.HandleFunc("/intel", func(w http.ResponseWriter, r *http.Request) {
		record("/intel", w, map[string]any{
			"host": r.URL.Query().Get("host"),
			"dns": map[string]any{
				"example.com": map[string]any{"host": "example.com", "ips": []string{"93.184.216.34"}, "cname": "edge.example.net", "ptr": map[string]string{"93.184.216.34": "example.com"}, "asn": []map[string]any{{"ip": "93.184.216.34", "asn": 15133, "org": "EDGECAST"}}},
			},
			"probes": map[string]any{
				"robots": map[string]any{"check": "robots", "status": "ok", "data": map[string]any{"disallow": []string{"/admin"}}},
			},
		})
	})
	mux.HandleFunc("/graph.png", func(w http.ResponseWriter, r *http.Request) {
		hits.inc("/graph.png")
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte{
			0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
			0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
			0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
			0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
			0x89, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x44, 0x41,
			0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
			0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
			0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
			0x42, 0x60, 0x82,
		})
	})
	mux.HandleFunc("/links", func(w http.ResponseWriter, r *http.Request) {
		record("/links", w, map[string]any{
			"url":   "https://example.com/",
			"title": "Example",
			"count": 1,
			"links": []map[string]any{
				{"ref": "e1", "href": "https://example.com/about", "text": "About"},
			},
		})
	})
	return httptest.NewServer(mux), hits
}

func connectTestMCP(t *testing.T, endpoint string, token string) *mcp.ClientSession {
	t.Helper()
	httpClient := &http.Client{
		Timeout:   30 * time.Second,
		Transport: &bearerRoundTripper{token: token, base: http.DefaultTransport},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	sess, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           httpClient,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	return sess
}

func callToolResult(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s: tool error: %v", name, res.Content)
	}
	return res
}

// callToolError calls a tool that is expected to fail and returns its message.
func callToolError(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if !res.IsError {
		t.Fatalf("%s: expected a tool error, got %q", name, textOf(res))
	}
	return textOf(res)
}

// textOf joins the text blocks of a tool result, ignoring image blocks.
func textOf(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func callToolText(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	return textOf(callToolResult(t, sess, name, args))
}

func TestMCPAllToolsAgainstFakeStreamer(t *testing.T) {
	const token = "integration-test-token-32chars-minimum!!"
	streamer, hits := newFakeStreamer()
	defer streamer.Close()

	mem := store.NewMemStore()
	st := mem
	cache := store.NewMemCache()
	orch, err := orchestrator.New("unix:///nonexistent/docker.sock")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		MCPEnabled:           true,
		MCPTokens:            []string{token},
		BrowserType:          "chromium",
		Browsers:             map[string]config.BrowserEntry{"chromium": {Enabled: true}},
		DisableURLValidation: true,
	}
	apiH := api.New(st, cache, orch, cfg)

	sessionID := uuid.New().String()
	sid, _ := uuid.Parse(sessionID)
	if err := st.CreateSession(context.Background(), &models.Session{
		ID: sid, Status: models.SessionStatusRunning, TargetURL: "https://example.com",
	}); err != nil {
		t.Fatal(err)
	}
	addr := strings.TrimPrefix(streamer.URL, "http://")
	if err := cache.Set(context.Background(), sessionAddrKey(sessionID), addr, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := cache.Set(context.Background(), controlTokenKey(sessionID), "owner-token", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := cache.Set(context.Background(), mcpOwnerKey(sessionID), tokenFingerprint(token), 0); err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	Mount(r, cfg, Deps{API: apiH, Store: st, Cache: cache, Cfg: cfg})
	srv := httptest.NewServer(r)
	defer srv.Close()

	mcpSess := connectTestMCP(t, srv.URL+"/mcp", token)
	defer mcpSess.Close()

	tools, err := mcpSess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	wantTools := []string{
		"create_session", "navigate", "set_session_data", "inspect_session", "snapshot", "screenshot", "click", "type",
		"get_network", "get_headers", "get_posture", "get_redirects", "get_trackers", "host_intel", "probe_host",
		"resource_graph", "get_links", "close_session",
		"press_key", "scroll", "wait_for", "history", "tabs", "attach_session",
		"hover", "fill_form", "read_page", "session_time",
		"request_human", "wait_for_human", "request_control",
	}
	if len(tools.Tools) != len(wantTools) {
		t.Fatalf("tools = %d, want %d", len(tools.Tools), len(wantTools))
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
		if tool.Annotations == nil {
			t.Fatalf("tool %q has no annotations", tool.Name)
		}
		switch tool.Name {
		case "snapshot", "read_page", "get_network", "wait_for", "get_links":
			if !tool.Annotations.ReadOnlyHint {
				t.Fatalf("%q must be marked read-only", tool.Name)
			}
		case "close_session":
			if tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
				t.Fatalf("close_session must be marked destructive")
			}
		}
	}
	for _, w := range wantTools {
		if !names[w] {
			t.Fatalf("missing tool %q", w)
		}
	}

	callToolText(t, mcpSess, "navigate", map[string]any{"session_id": sessionID, "url": "https://example.com/page", "wait_document": false})
	if hits.count("/navigate") != 1 {
		t.Fatalf("navigate hits = %d", hits.count("/navigate"))
	}

	seedOut := callToolText(t, mcpSess, "set_session_data", map[string]any{
		"session_id":    sessionID,
		"cookies":       []map[string]any{{"name": "sid", "value": "abc"}},
		"local_storage": map[string]string{"token": "t"},
	})
	if hits.count("/seed") != 1 {
		t.Fatalf("seed hits = %d", hits.count("/seed"))
	}
	if !strings.Contains(seedOut, `"cookies":1`) {
		t.Fatalf("set_session_data result = %s, want the streamer counts", seedOut)
	}

	inspect := callToolText(t, mcpSess, "inspect_session", map[string]any{"session_id": sessionID})
	if !strings.Contains(inspect, "entry_count") {
		t.Fatalf("inspect_session: %s", inspect)
	}

	shotRes := callToolResult(t, mcpSess, "screenshot", map[string]any{"session_id": sessionID, "format": "png"})
	shotText := textOf(shotRes)
	if strings.Contains(shotText, "data_base64") {
		t.Fatalf("screenshot text block must not duplicate the image: %s", shotText)
	}
	var shotImages int
	for _, c := range shotRes.Content {
		if img, ok := c.(*mcp.ImageContent); ok {
			shotImages++
			if img.MIMEType != "image/png" || len(img.Data) == 0 {
				t.Fatalf("screenshot image block: mime=%q bytes=%d", img.MIMEType, len(img.Data))
			}
		}
	}
	if shotImages != 1 {
		t.Fatalf("screenshot image blocks = %d, want 1", shotImages)
	}

	snap := callToolText(t, mcpSess, "snapshot", map[string]any{"session_id": sessionID})
	if strings.TrimSpace(snap) != `e1 link "Example"` {
		t.Fatalf("snapshot = %q, want one compact line", snap)
	}
	if js := callToolText(t, mcpSess, "snapshot", map[string]any{"session_id": sessionID, "format": "json"}); !strings.Contains(js, `"x":10`) {
		t.Fatalf("snapshot format=json must keep coordinates: %s", js)
	}
	if hits.count("/snapshot") < 3 {
		t.Fatalf("snapshot hits = %d, want >=2 (inspect_session + snapshot)", hits.count("/snapshot"))
	}

	clickOut := callToolText(t, mcpSess, "click", map[string]any{"session_id": sessionID, "ref": "e1", "accept_dialog": true, "prompt_text": "x"})
	if hits.count("/click") != 1 {
		t.Fatalf("click hits = %d", hits.count("/click"))
	}
	if !strings.Contains(clickOut, `now at https://example.com/page "Example Page"`) {
		t.Fatalf("click must report where the page is: %q", clickOut)
	}
	if msg := callToolError(t, mcpSess, "click", map[string]any{"session_id": sessionID, "ref": "e999"}); !strings.Contains(msg, "call snapshot again") {
		t.Fatalf("stale ref must say how to recover: %q", msg)
	}

	if out := callToolText(t, mcpSess, "press_key", map[string]any{"session_id": sessionID, "key": "Enter"}); !strings.Contains(out, "pressed Enter") {
		t.Fatalf("press_key = %q", out)
	}
	callToolText(t, mcpSess, "scroll", map[string]any{"session_id": sessionID})
	if hits.count("/key") != 1 || hits.count("/scroll") != 1 {
		t.Fatalf("key hits = %d, scroll hits = %d", hits.count("/key"), hits.count("/scroll"))
	}
	if out := callToolText(t, mcpSess, "history", map[string]any{"session_id": sessionID, "action": "back"}); !strings.Contains(out, "back; now at") {
		t.Fatalf("history = %q", out)
	}
	if out := callToolText(t, mcpSess, "tabs", map[string]any{"session_id": sessionID}); !strings.Contains(out, "* 1 https://example.com/page") || !strings.Contains(out, "  2 https://example.com/other") {
		t.Fatalf("tabs = %q", out)
	}
	if out := callToolText(t, mcpSess, "wait_for", map[string]any{"session_id": sessionID, "text": "example", "timeout_ms": 2000}); !strings.Contains(out, "condition met") {
		t.Fatalf("wait_for = %q", out)
	}
	if msg := callToolError(t, mcpSess, "wait_for", map[string]any{"session_id": sessionID, "text_gone": "Example", "timeout_ms": 400}); !strings.Contains(msg, "timed out") {
		t.Fatalf("wait_for on text that stays must time out: %q", msg)
	}

	callToolText(t, mcpSess, "type", map[string]any{"session_id": sessionID, "text": "hello", "ref": "e1"})
	if hits.count("/type") != 1 {
		t.Fatalf("type hits = %d", hits.count("/type"))
	}

	if out := callToolText(t, mcpSess, "read_page", map[string]any{"session_id": sessionID}); !strings.Contains(out, "# Hello") {
		t.Fatalf("read_page = %q", out)
	}
	fields := []map[string]any{{"ref": "e1", "value": "Ada"}}
	if out := callToolText(t, mcpSess, "fill_form", map[string]any{"session_id": sessionID, "fields": fields}); !strings.Contains(out, `holds "Ada"`) {
		t.Fatalf("fill_form = %q", out)
	}
	if out := callToolText(t, mcpSess, "hover", map[string]any{"session_id": sessionID, "x": 5, "y": 6}); !strings.Contains(out, "hovering 5,6; nothing on the page changed") {
		t.Fatalf("hover = %q", out)
	}
	if out := callToolText(t, mcpSess, "session_time", map[string]any{"session_id": sessionID}); !strings.Contains(out, `"unlimited":true`) {
		t.Fatalf("session_time = %q", out)
	}

	netBody := callToolText(t, mcpSess, "get_network", map[string]any{"session_id": sessionID})
	if !strings.Contains(netBody, "connection_id") || !strings.Contains(netBody, "full-path-unclipped") {
		t.Fatalf("get_network body: %s", netBody)
	}

	// A filtered/limited get_network must not strip fields added later.
	limitedNet := callToolText(t, mcpSess, "get_network", map[string]any{"session_id": sessionID, "type": "Document", "limit": 1})
	if !strings.Contains(limitedNet, "connection_id") {
		t.Fatalf("filtered get_network dropped fields: %s", limitedNet)
	}

	// host_contains matches the hostname; a path or query only matches
	// url_contains. Both tools that read the capture must agree.
	byHost := callToolText(t, mcpSess, "get_network", map[string]any{"session_id": sessionID, "host_contains": "cdn.other.example"})
	if !strings.Contains(byHost, "app.js") || strings.Contains(byHost, "full-path-unclipped") {
		t.Fatalf("get_network host_contains: %s", byHost)
	}
	byPath := callToolText(t, mcpSess, "get_network", map[string]any{"session_id": sessionID, "host_contains": "/full-path"})
	if !strings.Contains(byPath, `"count":0`) {
		t.Fatalf("get_network host_contains must not match a path: %s", byPath)
	}
	byURL := callToolText(t, mcpSess, "get_network", map[string]any{"session_id": sessionID, "url_contains": "/full-path"})
	if !strings.Contains(byURL, "full-path-unclipped") {
		t.Fatalf("get_network url_contains: %s", byURL)
	}
	headersByHost := callToolText(t, mcpSess, "get_headers", map[string]any{"session_id": sessionID, "host_contains": "example.com"})
	if !strings.Contains(headersByHost, "strict-transport-security") {
		t.Fatalf("get_headers host_contains: %s", headersByHost)
	}

	headersBody := callToolText(t, mcpSess, "get_headers", map[string]any{"session_id": sessionID, "limit": 1})
	if !strings.Contains(headersBody, "strict-transport-security") || !strings.Contains(headersBody, "TLS 1.3") {
		t.Fatalf("get_headers body: %s", headersBody)
	}

	postureBody := callToolText(t, mcpSess, "get_posture", map[string]any{"session_id": sessionID})
	if !strings.Contains(postureBody, `"grade":"C"`) {
		t.Fatalf("get_posture body: %s", postureBody)
	}

	redirectsBody := callToolText(t, mcpSess, "get_redirects", map[string]any{"session_id": sessionID})
	if !strings.Contains(redirectsBody, `"status":301`) {
		t.Fatalf("get_redirects body: %s", redirectsBody)
	}

	trackersBody := callToolText(t, mcpSess, "get_trackers", map[string]any{"session_id": sessionID})
	if !strings.Contains(trackersBody, "Google Analytics") || !strings.Contains(trackersBody, "cookie_fingerprints") {
		t.Fatalf("get_trackers body: %s", trackersBody)
	}

	hostBody := callToolText(t, mcpSess, "host_intel", map[string]any{"session_id": sessionID, "host": "example.com"})
	if !strings.Contains(hostBody, "EDGECAST") {
		t.Fatalf("host_intel body: %s", hostBody)
	}

	probeBody := callToolText(t, mcpSess, "probe_host", map[string]any{"session_id": sessionID, "host": "example.com", "checks": "robots"})
	if !strings.Contains(probeBody, `"status":"ok"`) {
		t.Fatalf("probe_host body: %s", probeBody)
	}
	if hits.count("/network") < 2 {
		t.Fatalf("network hits = %d, want >=2 (inspect_session + get_network)", hits.count("/network"))
	}

	graphBody := callToolText(t, mcpSess, "resource_graph", map[string]any{
		"session_id": sessionID, "theme": "light", "expand": "all", "scale": 1,
	})
	if !strings.Contains(graphBody, `"format":"png"`) || !strings.Contains(graphBody, `"theme":"light"`) {
		t.Fatalf("resource_graph body: %s", graphBody)
	}
	if hits.count("/graph.png") != 1 {
		t.Fatalf("graph hits = %d, want 1", hits.count("/graph.png"))
	}

	linksBody := callToolText(t, mcpSess, "get_links", map[string]any{"session_id": sessionID, "limit": 10})
	if !strings.Contains(linksBody, "https://example.com/about") || !strings.Contains(linksBody, `"ref":"e1"`) {
		t.Fatalf("get_links body: %s", linksBody)
	}
	if hits.count("/links") != 1 {
		t.Fatalf("links hits = %d, want 1", hits.count("/links"))
	}

	closeOut := callToolText(t, mcpSess, "close_session", map[string]any{"session_id": sessionID})
	if closeOut != "terminated" {
		t.Fatalf("close_session = %q", closeOut)
	}
	row, _ := st.GetSession(context.Background(), sid)
	if row != nil && row.Status == models.SessionStatusRunning {
		t.Fatalf("session still running after close")
	}
}

func TestMCP_CreateSessionRequiresURL(t *testing.T) {
	const token = "integration-test-token-32chars-minimum!!"
	mem := store.NewMemStore()
	st := mem
	cache := store.NewMemCache()
	orch, _ := orchestrator.New("unix:///nonexistent/docker.sock")
	cfg := &config.Config{
		MCPEnabled:           true,
		MCPTokens:            []string{token},
		BrowserType:          "chromium",
		Browsers:             map[string]config.BrowserEntry{"chromium": {Enabled: true}},
		DisableURLValidation: true,
	}
	apiH := api.New(st, cache, orch, cfg)
	r := chi.NewRouter()
	Mount(r, cfg, Deps{API: apiH, Store: st, Cache: cache, Cfg: cfg})
	srv := httptest.NewServer(r)
	defer srv.Close()

	mcpSess := connectTestMCP(t, srv.URL+"/mcp", token)
	defer mcpSess.Close()

	res, err := mcpSess.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "create_session",
		Arguments: map[string]any{"url": ""},
	})
	if err != nil {
		return
	}
	if !res.IsError {
		t.Fatal("expected tool error for empty url")
	}
}

// bearerRoundTripper adds the Bearer token to outgoing MCP requests.
type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b *bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(req)
}

func TestMCP_HTTPRoutes(t *testing.T) {
	const token = "route-test-token-32-characters-min!!"
	r := chi.NewRouter()
	cfg := &config.Config{MCPEnabled: true, MCPTokens: []string{token}}
	Mount(r, cfg, Deps{
		API:   api.New(store.NewMemStore(), store.NewMemCache(), nil, cfg),
		Store: store.NewMemStore(),
		Cache: store.NewMemCache(),
		Cfg:   cfg,
	})
	srv := httptest.NewServer(r)
	defer srv.Close()

	for _, tc := range []struct {
		method string
		auth   bool
		want   int
	}{
		{http.MethodGet, false, http.StatusUnauthorized},
		{http.MethodPost, false, http.StatusUnauthorized},
		{http.MethodPost, true, http.StatusBadRequest}, // missing MCP JSON body
	} {
		req, _ := http.NewRequest(tc.method, srv.URL+"/mcp", strings.NewReader("{}"))
		if tc.auth {
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.want && !(tc.auth && tc.method == http.MethodPost && resp.StatusCode == http.StatusOK) {
			// POST with auth may be 200 or 400 depending on MCP parse; allow 200/400
			if tc.auth && tc.method == http.MethodPost && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusBadRequest) {
				continue
			}
			t.Fatalf("%s auth=%v: status %d want %d", tc.method, tc.auth, resp.StatusCode, tc.want)
		}
	}
}
