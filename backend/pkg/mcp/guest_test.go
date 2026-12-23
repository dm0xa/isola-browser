package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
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

type guestFixture struct {
	url   string
	sid   string
	cache *store.MemCache
	paths *[]string
}

// newGuestFixture is a session a person opened in the viewer, with the REST API
// and MCP mounted. image says whether the sandbox knows ?since=.
func newGuestFixture(t *testing.T, knowsSince bool) guestFixture {
	t.Helper()
	paths := &[]string{}
	streamer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.URL.Path)
		if since := r.URL.Query().Get("since"); knowsSince && since != "" {
			w.Header().Set("X-Isola-Since", since)
		}
		_, _ = w.Write([]byte(`{"nodes":[],"total":0,"entries":[],"tabs":[{"id":1,"url":"https://shop.test/","title":"Shop","active":true}]}`))
	}))
	t.Cleanup(streamer.Close)
	st := store.NewMemStore()
	t.Cleanup(func() { st.Close() })
	cache := store.NewMemCache()
	orch, err := orchestrator.New("unix:///nonexistent/docker.sock")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{MCPEnabled: true, MCPTokens: []string{tokenA, tokenB}, SessionMaxMin: 60, SessionExtendMin: 5, DisableURLValidation: true}
	id := uuid.New()
	if err := st.CreateSession(context.Background(), &models.Session{ID: id, Status: models.SessionStatusRunning, TargetURL: "https://shop.test"}); err != nil {
		t.Fatal(err)
	}
	_ = cache.Set(context.Background(), sessionAddrKey(id.String()), strings.TrimPrefix(streamer.URL, "http://"), time.Hour)
	_ = cache.Set(context.Background(), controlTokenKey(id.String()), "owner", time.Hour)
	h := api.New(st, cache, orch, cfg)
	r := chi.NewRouter()
	h.RegisterRoutes(r)
	Mount(r, cfg, Deps{API: h, Store: st, Cache: cache, Cfg: cfg})
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return guestFixture{srv.URL, id.String(), cache, paths}
}

// owner calls the REST API as the person in the viewer.
func (f guestFixture) owner(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, f.url+"/api/sessions/"+f.sid+"/agent"+path, bytes.NewBufferString(body))
	req.Header.Set("X-Session-Token", "owner")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (f guestFixture) join(t *testing.T, act bool) *mcp.ClientSession {
	t.Helper()
	code, inv := f.owner(t, http.MethodPost, "/invite", `{"act":`+strconv.FormatBool(act)+`}`)
	if code != http.StatusOK {
		t.Fatalf("invite: %d %v", code, inv)
	}
	c := connectTestMCP(t, f.url+"/mcp", tokenA)
	t.Cleanup(func() { c.Close() })
	// People paste codes in any shape.
	got := callToolText(t, c, "attach_session", map[string]any{"invite": " " + strings.ToLower(inv["code"].(string))})
	if !strings.Contains(got, f.sid) || !strings.Contains(got, "https://shop.test/") {
		t.Fatalf("attach: %q", got)
	}
	return c
}

func (f guestFixture) args(extra ...any) map[string]any {
	m := map[string]any{"session_id": f.sid}
	for i := 0; i < len(extra); i += 2 {
		m[extra[i].(string)] = extra[i+1]
	}
	return m
}

func TestInviteCodeWorksOnce(t *testing.T) {
	f := newGuestFixture(t, true)
	c := connectTestMCP(t, f.url+"/mcp", tokenA)
	defer c.Close()
	if msg := callToolError(t, c, "snapshot", f.args()); msg != "session not found" {
		t.Fatalf("before the invite: %q", msg)
	}
	_, first := f.owner(t, http.MethodPost, "/invite", `{}`)
	_, second := f.owner(t, http.MethodPost, "/invite", `{}`)
	if _, st := f.owner(t, http.MethodGet, "", ""); st["state"] != "invited" || st["act"] != false {
		t.Errorf("status = %v", st)
	}
	if msg := callToolError(t, c, "attach_session", map[string]any{"invite": first["code"]}); !strings.Contains(msg, "ask the person for a new one") {
		t.Errorf("a replaced code: %q", msg)
	}
	callToolText(t, c, "attach_session", map[string]any{"invite": second["code"]})
	other := connectTestMCP(t, f.url+"/mcp", tokenB)
	defer other.Close()
	callToolError(t, other, "attach_session", map[string]any{"invite": second["code"]})
	if msg := callToolError(t, other, "snapshot", f.args()); msg != "session not found" {
		t.Errorf("another agent: %q", msg)
	}
	if code, _ := f.owner(t, http.MethodPost, "/invite", `{}`); code != http.StatusConflict {
		t.Errorf("a second agent invited next to the first: %d", code)
	}

	// Cancelling makes an unused code worthless.
	f.owner(t, http.MethodDelete, "", "")
	_, third := f.owner(t, http.MethodPost, "/invite", `{}`)
	f.owner(t, http.MethodDelete, "", "")
	callToolError(t, c, "attach_session", map[string]any{"invite": third["code"]})
}

func TestAgentRoutesNeedTheOwner(t *testing.T) {
	f := newGuestFixture(t, true)
	for path, method := range map[string]string{"/agent": "GET", "/agent/invite": "POST", "/agent/help": "POST"} {
		req, _ := http.NewRequest(method, f.url+"/api/sessions/"+f.sid+path, strings.NewReader(`{"status":"done"}`))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s without the token: %d", method, path, resp.StatusCode)
		}
	}
}

// Every tool needs a decision about guests; a new one is refused until it has.
func TestEveryToolHasAGuestRule(t *testing.T) {
	f := newGuestFixture(t, true)
	c := f.join(t, false)
	tools, err := c.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if _, ok := guestTools[tool.Name]; !ok && tool.Name != "create_session" && tool.Name != "attach_session" {
			t.Errorf("%s is missing in guestTools", tool.Name)
		}
	}
}

func TestLookOnlyGuest(t *testing.T) {
	f := newGuestFixture(t, true)
	c := f.join(t, false)
	callToolText(t, c, "snapshot", f.args())
	callToolText(t, c, "get_network", f.args())
	callToolText(t, c, "tabs", f.args())
	*f.paths = nil
	for name, args := range map[string]map[string]any{
		"click": f.args("ref", "e1"), "type": f.args("text", "x"), "press_key": f.args("key", "Enter"), "scroll": f.args(),
		"navigate": f.args("url", "https://shop.test/"), "history": f.args("action", "back"), "tabs": f.args("action", "new"),
		"hover": f.args("ref", "e1"), "fill_form": f.args("fields", []map[string]any{{"ref": "e1", "value": "x"}}), "probe_host": f.args("host", "shop.test"),
	} {
		if msg := callToolError(t, c, name, args); msg != errLookOnly.Error() {
			t.Errorf("%s: %q", name, msg)
		}
	}
	for name, args := range map[string]map[string]any{
		"close_session": f.args(), "set_session_data": f.args("headers", []map[string]any{{"name": "a", "value": "b"}}), "session_time": f.args("extend", true),
	} {
		if msg := callToolError(t, c, name, args); msg != errNotYours.Error() {
			t.Errorf("%s: %q", name, msg)
		}
	}
	if len(*f.paths) != 0 {
		t.Errorf("a refused tool still reached the browser: %v", *f.paths)
	}
}

// A full-page screenshot scrolls the page the person is looking at.
func TestLookOnlyGuestCannotScrollForAScreenshot(t *testing.T) {
	f := newGuestFixture(t, true)
	c := f.join(t, false)
	*f.paths = nil
	if msg := callToolError(t, c, "screenshot", f.args("full_page", true)); !strings.Contains(msg, "request_control") {
		t.Errorf("full page: %q", msg)
	}
	if len(*f.paths) != 0 {
		t.Errorf("the sandbox was asked for %v", *f.paths)
	}
	if msg := callToolError(t, c, "screenshot", f.args()); strings.Contains(msg, "request_control") {
		t.Errorf("plain screenshot refused: %q", msg)
	}
}

func TestGuestAsksForControl(t *testing.T) {
	f := newGuestFixture(t, true)
	c := f.join(t, false)
	for _, allow := range []string{"false", "true"} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			for range 100 {
				if _, st := f.owner(t, http.MethodGet, "", ""); st["ask"] == "Fill in the form" {
					f.owner(t, http.MethodPatch, "", `{"act":`+allow+`}`)
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Error("the viewer never saw the request")
		}()
		got := callToolText(t, c, "request_control", f.args("reason", "Fill in the form"))
		<-done
		if want := map[string]string{"false": "look only", "true": "you may act now"}[allow]; !strings.Contains(got, want) {
			t.Errorf("act=%s: %q", allow, got)
		}
	}
	callToolText(t, c, "scroll", f.args())
	if _, st := f.owner(t, http.MethodGet, "", ""); st["last_tool"] != "scroll" || st["act"] != true {
		t.Errorf("status = %v", st)
	}
}

func TestPauseAndRemove(t *testing.T) {
	f := newGuestFixture(t, true)
	c := f.join(t, true)
	f.owner(t, http.MethodPatch, "", `{"paused":true}`)
	for _, tool := range []string{"snapshot", "scroll"} {
		if msg := callToolError(t, c, tool, f.args()); msg != errPaused.Error() {
			t.Errorf("%s while paused: %q", tool, msg)
		}
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		f.owner(t, http.MethodPatch, "", `{"paused":false}`)
	}()
	if got := callToolText(t, c, "wait_for_human", f.args()); !strings.Contains(got, "let you continue") {
		t.Errorf("after the pause: %q", got)
	}
	f.owner(t, http.MethodDelete, "", "")
	for _, tool := range []string{"snapshot", "scroll", "wait_for_human"} {
		if msg := callToolError(t, c, tool, f.args()); msg != errRemoved.Error() {
			t.Errorf("%s after removal: %q", tool, msg)
		}
	}
	if code, _ := f.owner(t, http.MethodPatch, "", `{"act":true}`); code != http.StatusNotFound {
		t.Errorf("changing a removed agent: %d", code)
	}
	f.join(t, false)
}

func TestGuestWaitsForThePerson(t *testing.T) {
	f := newGuestFixture(t, true)
	c := f.join(t, true)
	// Whole milliseconds, like the stored value; the rest would count as waiting too little.
	touched := time.Now().Add(-personIdle + time.Second).Truncate(time.Millisecond)
	_ = f.cache.Set(context.Background(), "session:"+f.sid+":person_touch", strconv.FormatInt(touched.UnixMilli(), 10), time.Hour)
	callToolText(t, c, "snapshot", f.args())
	if time.Since(touched) >= personIdle {
		t.Fatal("looking must not wait")
	}
	got := callToolText(t, c, "scroll", f.args())
	if time.Since(touched) < personIdle || !strings.Contains(got, "was using the page") {
		t.Errorf("did not wait: %q", got)
	}
}

func TestGuestHelpShowsInTheViewer(t *testing.T) {
	f := newGuestFixture(t, true)
	c := f.join(t, false)
	if msg := callToolError(t, c, "request_human", f.args("instruction", "Sign in")); !strings.Contains(msg, "kind=check") {
		t.Errorf("a sign-in in the default mode: %q", msg)
	}
	got := callToolText(t, c, "request_human", f.args("instruction", "Solve it", "kind", "check"))
	if strings.Contains(got, "/handover/") {
		t.Errorf("a link into the person's own session: %q", got)
	}
	if _, st := f.owner(t, http.MethodGet, "", ""); st["help"] != "Solve it" {
		t.Errorf("status = %v", st)
	}
	callToolError(t, c, "snapshot", f.args())
	if code, _ := f.owner(t, http.MethodPost, "/help", `{"status":"done"}`); code != http.StatusOK {
		t.Errorf("finish: %d", code)
	}
	if got := callToolText(t, c, "wait_for_human", f.args()); !strings.Contains(got, "the person is done") {
		t.Errorf("wait: %q", got)
	}
	callToolText(t, c, "snapshot", f.args())
}

// An older sandbox image ignores the limit and would hand over everything.
func TestGuestNetworkFailsClosed(t *testing.T) {
	f := newGuestFixture(t, false)
	c := f.join(t, true)
	for _, tool := range []string{"get_network", "get_headers", "get_posture", "get_trackers", "resource_graph", "get_redirects", "inspect_session"} {
		if msg := callToolError(t, c, tool, f.args()); !strings.Contains(msg, "too old") {
			t.Errorf("%s: %q", tool, msg)
		}
	}
}
