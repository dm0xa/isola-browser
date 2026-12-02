package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/dm0xa/isola-browser/backend/pkg/config"
	"github.com/dm0xa/isola-browser/backend/pkg/models"
	"github.com/dm0xa/isola-browser/backend/pkg/orchestrator"
	"github.com/dm0xa/isola-browser/backend/pkg/store"
)

// TestGetSessionReportsTorExit pins the exit-relay fields: a Tor session shows
// the exit cached when it became ready, a non-Tor session never does even if a
// stale entry exists, and an unknown exit leaves both fields out of the body.
func TestGetSessionReportsTorExit(t *testing.T) {
	tests := []struct {
		name        string
		torEnabled  bool
		cached      string // raw JSON in the tor_exit cache key; empty = none
		wantIP      string
		wantCountry string
	}{
		{name: "tor session reports cached exit", torEnabled: true, cached: `{"ip":"203.0.113.7","country":"se"}`, wantIP: "203.0.113.7", wantCountry: "se"},
		{name: "tor session without country", torEnabled: true, cached: `{"ip":"203.0.113.7"}`, wantIP: "203.0.113.7"},
		{name: "tor session with no cached exit", torEnabled: true},
		{name: "non-tor session ignores cache", torEnabled: false, cached: `{"ip":"203.0.113.7","country":"se"}`},
		{name: "malformed cache entry is ignored", torEnabled: true, cached: `not-json`},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			st := store.NewMemStore()
			cache := store.NewMemCache()
			orch, err := orchestrator.New("unix:///nonexistent/docker.sock") // lazy — no docker needed
			if err != nil {
				t.Fatal(err)
			}
			h := New(st, cache, orch, &config.Config{SessionMaxMin: 30, SessionDefaultMin: 10})

			ctx := context.Background()
			sid := uuid.New()
			if err := st.CreateSession(ctx, &models.Session{
				ID:         sid,
				Status:     models.SessionStatusProvisioning,
				TargetURL:  "https://example.com",
				TorEnabled: tt.torEnabled,
				CreatedAt:  time.Now(),
			}); err != nil {
				t.Fatal(err)
			}
			if err := st.ActivateSession(ctx, sid, "container-1", "127.0.0.1", 5900, 10*time.Minute); err != nil {
				t.Fatal(err)
			}
			const controlToken = "the-real-control-token"
			if err := cache.Set(ctx, "session:"+sid.String()+":control_token", controlToken, time.Hour); err != nil {
				t.Fatal(err)
			}
			if tt.cached != "" {
				if err := cache.Set(ctx, "session:"+sid.String()+":tor_exit", tt.cached, time.Hour); err != nil {
					t.Fatal(err)
				}
			}

			req := httptest.NewRequest(http.MethodGet, "/api/sessions/"+sid.String(), nil)
			req.Header.Set("X-Session-Token", controlToken)
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("id", sid.String())
			req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

			w := httptest.NewRecorder()
			h.GetSession(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			var body map[string]any
			if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}

			gotIP, hasIP := body["tor_exit_ip"].(string)
			if !hasIP {
				gotIP = ""
			}
			gotCountry, hasCountry := body["tor_exit_country"].(string)
			if !hasCountry {
				gotCountry = ""
			}
			if gotIP != tt.wantIP || gotCountry != tt.wantCountry {
				t.Fatalf("tor_exit = (%q, %q), want (%q, %q)", gotIP, gotCountry, tt.wantIP, tt.wantCountry)
			}
			if tt.wantIP == "" && (hasIP || hasCountry) {
				t.Fatalf("tor_exit fields must be omitted when unknown, body has ip=%v country=%v", hasIP, hasCountry)
			}
		})
	}
}
