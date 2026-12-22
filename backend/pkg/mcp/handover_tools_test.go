package mcp

import (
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

type handoverFixture struct {
	svc  *Service
	ctx  context.Context
	id   string
	http *httptest.Server
}

func newHandoverFixture(t *testing.T, mode string, sites []string) handoverFixture {
	t.Helper()
	streamer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nodes":[],"total":0,"tabs":[{"id":1,"url":"https://shop.test/account","title":"Account","active":true}]}`))
	}))
	t.Cleanup(streamer.Close)
	ctx := context.Background()
	mem := store.NewMemStore()
	t.Cleanup(func() { mem.Close() })
	cache := store.NewMemCache()
	orch, err := orchestrator.New("unix:///nonexistent/docker.sock")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{SessionMaxMin: 60, SessionExtendMin: 5, CORSOrigin: "https://isola.example"}
	h := api.New(mem, cache, orch, cfg)
	id := uuid.New()
	if err := mem.CreateSession(ctx, &models.Session{ID: id, Status: models.SessionStatusProvisioning, Mode: mode, AllowedSites: sites}); err != nil {
		t.Fatal(err)
	}
	if err := mem.ActivateSession(ctx, id, "c", "127.0.0.1", 1, 2*time.Minute); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		controlTokenKey(id.String()): "token", mcpOwnerKey(id.String()): "",
		sessionAddrKey(id.String()): strings.TrimPrefix(streamer.URL, "http://"),
	} {
		_ = cache.Set(ctx, key, value, time.Hour)
	}
	r := chi.NewRouter()
	h.RegisterRoutes(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	ctx = context.WithValue(ctx, publicURLKey{}, func(path string) string { return "https://isola.example" + path })
	return handoverFixture{&Service{deps: Deps{API: h, Store: mem, Cache: cache, Cfg: cfg}}, ctx, id.String(), srv}
}

const testKey = "0123456789abcdef0123456789abcdef"

// request asks for help and opens the link, like a person does.
func (f handoverFixture) request(t *testing.T) (token, key string) {
	t.Helper()
	token = f.ask(t, "")
	if code, body := f.call(t, http.MethodPost, token+"/claim", testKey, ""); code != http.StatusOK {
		t.Fatalf("claim: %d %v", code, body)
	}
	return token, testKey
}

// ask returns the token of the link, or "" when none was needed.
func (f handoverFixture) ask(t *testing.T, kind string) string {
	t.Helper()
	res, _, err := f.svc.toolRequestHuman(f.ctx, nil, &requestHumanParams{SessionID: f.id, Kind: kind, Instruction: "Sign in"})
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(textOf(res), "https://isola.example/handover/")
	if !ok {
		if !strings.Contains(textOf(res), "No new link needed") {
			t.Fatalf("no link in %q", textOf(res))
		}
		return ""
	}
	return rest[:32]
}

func (f handoverFixture) call(t *testing.T, method, path, key, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, f.http.URL+"/api/handover/"+path, strings.NewReader(body))
	req.Header.Set("X-Handover-Key", key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode == http.StatusOK && resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("%s %s may be cached", method, path)
	}
	return resp.StatusCode, out
}

func (f handoverFixture) answer(t *testing.T, token, key, body string) int {
	t.Helper()
	code, _ := f.call(t, http.MethodPost, token, key, body)
	return code
}

func (f handoverFixture) wait(t *testing.T, ms int) string {
	t.Helper()
	res, _, err := f.svc.toolWaitForHuman(f.ctx, nil, &waitForHumanParams{SessionID: f.id, TimeoutMS: ms})
	if err != nil {
		t.Fatal(err)
	}
	return textOf(res)
}

func TestHandoverRoundTrip(t *testing.T) {
	f := newHandoverFixture(t, config.ModeRestricted, []string{"shop.test"})
	snapshot := func() (*mcp.CallToolResult, error) {
		res, _, err := f.svc.toolSnapshot(f.ctx, nil, &snapshotParams{SessionID: f.id})
		return res, err
	}
	token, key := f.request(t)

	if left, err := f.svc.sessionTime(f.ctx, f.id); err != nil || left.MinutesLeft < personMinutes {
		t.Errorf("a person was given %d minutes (%v)", left.MinutesLeft, err)
	}
	if _, err := snapshot(); err == nil || !strings.Contains(err.Error(), "wait_for_human") {
		t.Fatalf("the agent can look while a person types: %v", err)
	}
	if _, _, err := f.svc.streamerGET(f.ctx, f.id, "/snapshot"); err == nil {
		t.Fatal("a tool that was already polling can still look")
	}
	res, _, err := f.svc.toolWaitForHuman(f.ctx, nil, &waitForHumanParams{SessionID: f.id, TimeoutMS: 1})
	if err != nil || !strings.Contains(textOf(res), "still waiting") {
		t.Fatalf("wait = %v, %v", res, err)
	}

	if code := f.answer(t, token, key, `{"status":"waiting"}`); code != http.StatusBadRequest {
		t.Errorf("bad status: %d", code)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		f.answer(t, token, key, `{"status":"done"}`)
	}()
	res, _, err = f.svc.toolWaitForHuman(f.ctx, nil, &waitForHumanParams{SessionID: f.id})
	if err != nil || !strings.Contains(textOf(res), `the person is done; now at https://shop.test/account`) {
		t.Fatalf("done = %v, %v", res, err)
	}
	if _, err := snapshot(); err != nil {
		t.Errorf("the agent did not get the browser back: %v", err)
	}
	if code := f.answer(t, token, key, `{"status":"failed"}`); code != http.StatusNotFound {
		t.Errorf("a finished link still answers: %d", code)
	}
}

// The first browser to open a link is the only one it works for, and it stays
// usable for the agent's next request while the page is open.
func TestHandoverPageIsReused(t *testing.T) {
	f := newHandoverFixture(t, config.ModeRestricted, []string{"shop.test"})
	token := f.ask(t, "")
	if got := f.wait(t, 1); !strings.Contains(got, "not opened the link") {
		t.Errorf("unopened: %q", got)
	}
	if again := f.ask(t, ""); again != token {
		t.Error("asking again made the link in the chat useless")
	}
	if code, _ := f.call(t, http.MethodGet, token, "", ""); code != http.StatusConflict {
		t.Errorf("reading without a key: %d", code)
	}
	if code, _ := f.call(t, http.MethodPost, token+"/claim", "short", ""); code != http.StatusBadRequest {
		t.Errorf("a weak key: %d", code)
	}
	key := testKey
	f.call(t, http.MethodPost, token+"/claim", key, "")
	if grant, _ := f.svc.deps.Cache.Get(f.ctx, "handover:"+key); grant != f.id+"|2|" {
		t.Errorf("grant = %q", grant)
	}
	if code, _ := f.call(t, http.MethodPost, token+"/claim", strings.Repeat("0", 32), ""); code != http.StatusConflict {
		t.Errorf("a second browser got in: %d", code)
	}
	if code, _ := f.call(t, http.MethodPost, token+"/claim", key, ""); code != http.StatusOK {
		t.Errorf("reload: %d", code)
	}
	if got := f.wait(t, 1); !strings.Contains(got, "working on it") {
		t.Errorf("opened: %q", got)
	}
	if code := f.answer(t, token, "wrong", `{"status":"done"}`); code != http.StatusConflict {
		t.Errorf("answer from another browser: %d", code)
	}
	if code := f.answer(t, token, key, `{"status":"failed"}`); code != http.StatusOK {
		t.Errorf("answer: %d", code)
	}
	if _, err := f.svc.deps.Cache.Get(f.ctx, "handover:"+key); err == nil {
		t.Error("the page still controls the browser after the answer")
	}
	if got := f.wait(t, 1); !strings.Contains(got, "could not do it") {
		t.Errorf("failed: %q", got)
	}

	// The page is open: it notices the next request while it holds a read.
	_, before := f.call(t, http.MethodGet, token, key, "")
	go func() {
		time.Sleep(50 * time.Millisecond)
		if link := f.ask(t, "check"); link != "" {
			t.Error("a new link although the page is open")
		}
	}()
	_, after := f.call(t, http.MethodGet, token+"?version="+before["version"].(string), key, "")
	if after["status"] != "waiting" || after["check"] != true {
		t.Errorf("held read = %v", after)
	}
	if grant, _ := f.svc.deps.Cache.Get(f.ctx, "handover:"+key); grant != f.id+"|3|check" {
		t.Errorf("grant = %q", grant)
	}

	// The page was closed a while ago: a new link, and the old one is dead.
	_ = f.svc.deps.Cache.Set(f.ctx, "session:"+f.id+":help_seen", "1", time.Hour)
	if got := f.wait(t, 1); !strings.Contains(got, "without finishing") {
		t.Errorf("left: %q", got)
	}
	if next := f.ask(t, "check"); next == "" || next == token {
		t.Errorf("next link = %q", next)
	}
	if code, _ := f.call(t, http.MethodGet, token, key, ""); code != http.StatusNotFound {
		t.Errorf("replaced link: %d", code)
	}
	if _, err := f.svc.deps.Cache.Get(f.ctx, "handover:"+key); err == nil {
		t.Error("the replaced page still controls the browser")
	}
}

// When the agent has stopped waiting, the page must be able to say so, and the
// answer must still be there when the agent comes back.
func TestHandoverAgentGone(t *testing.T) {
	f := newHandoverFixture(t, "", nil)
	token := f.ask(t, "check")
	key := testKey
	f.call(t, http.MethodPost, token+"/claim", key, "")
	long := strconv.FormatInt(time.Now().Add(-2*time.Minute).UnixMilli(), 10)
	_ = f.svc.deps.Cache.Set(f.ctx, "session:"+f.id+":agent_seen", long, time.Hour)
	f.answer(t, token, key, `{"status":"done"}`)
	if _, st := f.call(t, http.MethodGet, token, key, ""); st["agent_stalled"] != true {
		t.Errorf("state = %v", st)
	}
	if got := f.wait(t, 1); !strings.Contains(got, "the person is done") {
		t.Errorf("late answer: %q", got)
	}
	if _, st := f.call(t, http.MethodGet, token, key, ""); st["agent_stalled"] != false {
		t.Errorf("the agent came back: %v", st)
	}
}

// A person may only be asked to sign in where certificates are checked and the
// session is held to known sites.
func TestHandoverNeedsLimits(t *testing.T) {
	for name, f := range map[string]handoverFixture{
		"hostile":  newHandoverFixture(t, "", nil),
		"no sites": newHandoverFixture(t, config.ModeRestricted, nil),
	} {
		_, _, err := f.svc.toolRequestHuman(f.ctx, nil, &requestHumanParams{SessionID: f.id, Instruction: "Sign in"})
		if err == nil || !strings.Contains(err.Error(), "allowed_sites") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestClaimedPageLearnsTheRequest(t *testing.T) {
	f := newHandoverFixture(t, config.ModeRestricted, []string{"shop.test"})
	token, key := f.request(t)
	_, st := f.call(t, http.MethodGet, token, key, "")
	if st["instruction"] != "Sign in" || st["id"] != f.id || st["status"] != "waiting" {
		t.Errorf("state = %v", st)
	}
	if _, leaked := st["token"]; leaked {
		t.Errorf("the control token must not be in the answer: %v", st)
	}
	if _, _, err := f.svc.toolRequestHuman(f.ctx, nil, &requestHumanParams{SessionID: f.id, Kind: "login", Instruction: "x"}); err == nil {
		t.Error("unknown kind accepted")
	}
}
