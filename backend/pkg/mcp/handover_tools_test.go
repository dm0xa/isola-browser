package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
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

func (f handoverFixture) request(t *testing.T) string {
	t.Helper()
	res, _, err := f.svc.toolRequestHuman(f.ctx, nil, &requestHumanParams{SessionID: f.id, Instruction: "Sign in"})
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(textOf(res), "https://isola.example/handover/")
	if !ok || len(rest) < 32 {
		t.Fatalf("no link in %q", textOf(res))
	}
	return rest[:32]
}

func (f handoverFixture) answer(t *testing.T, token, body string) int {
	t.Helper()
	resp, err := http.Post(f.http.URL+"/api/handover/"+token, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestHandoverRoundTrip(t *testing.T) {
	f := newHandoverFixture(t, config.ModeRestricted, []string{"shop.test"})
	snapshot := func() (*mcp.CallToolResult, error) {
		res, _, err := f.svc.toolSnapshot(f.ctx, nil, &snapshotParams{SessionID: f.id})
		return res, err
	}
	token := f.request(t)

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

	if code := f.answer(t, token, `{"status":"waiting"}`); code != http.StatusBadRequest {
		t.Errorf("bad status: %d", code)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		f.answer(t, token, `{"status":"done"}`)
	}()
	res, _, err = f.svc.toolWaitForHuman(f.ctx, nil, &waitForHumanParams{SessionID: f.id})
	if err != nil || !strings.Contains(textOf(res), `the person is done; now at https://shop.test/account`) {
		t.Fatalf("done = %v, %v", res, err)
	}
	if _, err := snapshot(); err != nil {
		t.Errorf("the agent did not get the browser back: %v", err)
	}
	if code := f.answer(t, token, `{"status":"failed"}`); code != http.StatusNotFound {
		t.Errorf("a finished link still answers: %d", code)
	}
}

func TestHandoverReplacedAndFailed(t *testing.T) {
	f := newHandoverFixture(t, config.ModeRestricted, []string{"shop.test"})
	first, second := f.request(t), f.request(t)
	if code := f.answer(t, first, `{"status":"done"}`); code != http.StatusNotFound {
		t.Errorf("a replaced link still answers: %d", code)
	}
	if code := f.answer(t, second, `{"status":"failed"}`); code != http.StatusOK {
		t.Errorf("answer: %d", code)
	}
	res, _, err := f.svc.toolWaitForHuman(f.ctx, nil, &waitForHumanParams{SessionID: f.id})
	if err != nil || !strings.Contains(textOf(res), "could not do it") {
		t.Fatalf("failed = %v, %v", res, err)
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

func TestGetHandover(t *testing.T) {
	f := newHandoverFixture(t, config.ModeRestricted, []string{"shop.test"})
	token := f.request(t)
	resp, err := http.Get(f.http.URL + "/api/handover/" + token)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 4096)
	n, _ := resp.Body.Read(buf)
	body := string(buf[:n])
	if resp.Header.Get("Cache-Control") != "no-store" || !strings.Contains(body, `"instruction":"Sign in"`) || !strings.Contains(body, f.id) {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
	if strings.Contains(body, `"token"`) {
		t.Errorf("the control token must not be in the answer: %s", body)
	}
}
