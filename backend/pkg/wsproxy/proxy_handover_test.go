package wsproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/dm0xa/isola-browser/backend/pkg/store"
)

// A handover link gives control of its own session's browser while it is open,
// and the connection ends when the person gives the browser back.
func TestHandoverTokenControlsUntilFinished(t *testing.T) {
	got := make(chan string, 1)
	knowsGuard := true
	container := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, http.Header{"X-Isola-Guard": map[bool][]string{true: r.URL.Query()["guard"]}[knowsGuard]})
		if err != nil {
			return
		}
		defer c.Close()
		for {
			_, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			got <- string(msg)
		}
	}))
	defer container.Close()

	ctx := context.Background()
	cache := store.NewMemCache()
	defer cache.Close()
	for _, id := range []string{"mine", "other"} {
		_ = cache.Set(ctx, "session:"+id, strings.TrimPrefix(container.URL, "http://"), time.Minute)
	}
	_ = cache.Set(ctx, "handover:tok", "mine|1|", time.Minute)

	p := New(cache, nil, nil)
	r := chi.NewRouter()
	r.Get("/ws/{sessionId}", p.HandleWebSocket)
	srv := httptest.NewServer(r)
	defer srv.Close()
	dial := func(path string) (*websocket.Conn, int) {
		c, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+path, http.Header{"Origin": {srv.URL}})
		if resp == nil {
			t.Fatalf("%s: %v", path, err)
		}
		return c, resp.StatusCode
	}

	for _, path := range []string{"/ws/other?channel=input&handover_token=tok", "/ws/mine?channel=input&handover_token=nope"} {
		if _, code := dial(path); code != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", path, code)
		}
	}

	c, code := dial("/ws/mine?channel=input&handover_token=tok")
	if code != http.StatusSwitchingProtocols {
		t.Fatalf("open handover: %d", code)
	}
	defer c.Close()
	if err := c.WriteMessage(websocket.TextMessage, []byte(`{"type":"keydown"}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-got:
		if msg != `{"type":"keydown"}` {
			t.Errorf("container got %q", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("input did not reach the browser")
	}

	_ = cache.Del(ctx, "handover:tok")
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _, err := c.ReadMessage()
	if err == nil || strings.Contains(err.Error(), "timeout") {
		t.Fatalf("the connection outlived the handover: %v", err)
	}
	if _, code := dial("/ws/mine?channel=input&handover_token=tok"); code != http.StatusUnauthorized {
		t.Errorf("finished handover: %d, want 401", code)
	}
	// A new request on the same page: the old connection must not carry on under
	// the old rules.
	_ = cache.Set(ctx, "handover:tok", "mine|2|", time.Minute)
	c2, _ := dial("/ws/mine?channel=input&handover_token=tok")
	defer c2.Close()
	_ = cache.Set(ctx, "handover:tok", "mine|3|check", time.Minute)
	_ = c2.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := c2.ReadMessage(); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Fatalf("the connection outlived its request: %v", err)
	}

	// While password fields are locked, input goes only where the lock is.
	c3, code := dial("/ws/mine?channel=input&handover_token=tok")
	if code != http.StatusSwitchingProtocols {
		t.Fatalf("guarded input: %d", code)
	}
	defer c3.Close()
	video, _ := dial("/ws/mine?channel=isola&handover_token=tok")
	defer video.Close()
	for _, msg := range []string{`{"type":"type","text":"x"}`, `{"type":"ping"}`} {
		_ = video.WriteMessage(websocket.TextMessage, []byte(msg))
	}
	select {
	case msg := <-got:
		if msg != `{"type":"ping"}` {
			t.Errorf("the video connection let input through: %q", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ping")
	}
	knowsGuard = false
	if _, code := dial("/ws/mine?channel=input&handover_token=tok"); code != http.StatusBadGateway {
		t.Errorf("an image without the lock: %d, want 502", code)
	}
	if v, err := cache.Get(ctx, "session:mine:person_touch"); err == nil {
		t.Errorf("a handover counted as the owner's input: %s", v)
	}
}

func TestIsPersonInput(t *testing.T) {
	for msg, want := range map[string]bool{
		`{"type":"mousedown","button":"left"}`: true, `{"type":"type","text":"a"}`: true, `{"type":"chord","combo":"Enter"}`: true,
		`{"type":"mousemove","x":1}`: false, `{"type":"mouseup","button":"left"}`: false, `{"type":"ping","ts":1}`: false, `{"type":"get_selection"}`: false, `{"type":"set_bitrate"}`: false, "": false,
	} {
		if isPersonInput([]byte(msg)) != want {
			t.Errorf("%s: want %v", msg, want)
		}
	}
}

func TestOwnerInputIsNoted(t *testing.T) {
	cache := store.NewMemCache()
	defer cache.Close()
	p := New(cache, nil, nil)
	p.notePersonInput("s")
	if _, err := cache.Get(context.Background(), "session:s:person_touch"); err != nil {
		t.Fatal(err)
	}
}
