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
	container := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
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
	_ = cache.Set(ctx, "handover:tok", "mine", time.Minute)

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
}
