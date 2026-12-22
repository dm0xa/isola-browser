package wsproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/dm0xa/isola-browser/backend/pkg/store"
)

// connectViewer relays one viewer to a stub streamer; disconnect closes it and
// waits for the relay handler to return.
func connectViewer(t *testing.T, cache *store.MemCache, sid string) (disconnect func()) {
	t.Helper()
	streamer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(streamer.Close)

	ctx := context.Background()
	cache.Set(ctx, "session:"+sid, strings.TrimPrefix(streamer.URL, "http://"), time.Minute)
	cache.Set(ctx, "session:"+sid+":control_token", "test-token", time.Minute)

	p := New(cache, nil, nil)
	returned := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(returned)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("sessionId", sid)
		p.HandleWebSocket(w, r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx)))
	}))
	t.Cleanup(srv.Close)

	conn, _, err := websocket.DefaultDialer.Dial(
		"ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/"+sid+"?session_token=test-token", http.Header{"Origin": {srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if n, _ := store.GetInt(cache, ctx, "viewer_count:"+sid); n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("viewer was never counted")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return func() {
		conn.Close()
		select {
		case <-returned:
		case <-time.After(5 * time.Second):
			t.Fatal("relay did not return")
		}
	}
}

// Finalizing a session clears its count while viewers are still attached; their
// disconnect must not bring the key back at -1.
func TestViewerCountStaysGoneAfterSessionEnds(t *testing.T) {
	cache := store.NewMemCache()
	defer cache.Close()
	sid := uuid.NewString()
	disconnect := connectViewer(t, cache, sid)

	cache.Del(context.Background(), "viewer_count:"+sid)
	disconnect()

	if v, err := cache.Get(context.Background(), "viewer_count:"+sid); err == nil {
		t.Fatalf("viewer_count = %q after the session ended, want no key", v)
	}
}

// A viewer may stay for hours, so the count must not expire under it.
func TestViewerCountDoesNotExpireWhileConnected(t *testing.T) {
	cache := store.NewMemCache()
	defer cache.Close()
	sid := uuid.NewString()
	disconnect := connectViewer(t, cache, sid)
	defer disconnect()

	time.Sleep(50 * time.Millisecond) // the TTL used to be set right after the count
	if e, ok := cache.SnapshotEntries()["viewer_count:"+sid]; !ok || !e.Expire.IsZero() {
		t.Fatalf("viewer_count expires at %v (present=%v), want no expiry", e.Expire, ok)
	}
}
