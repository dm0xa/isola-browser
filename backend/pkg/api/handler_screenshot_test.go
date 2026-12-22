package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func screenshotRequest(h *Handler, sid uuid.UUID, token, query string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/sessions/"+sid.String()+"/screenshot.png"+query, nil)
	req.Header.Set("X-Session-Token", token)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", sid.String())
	w := httptest.NewRecorder()
	h.GetScreenshot(w, req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx)))
	return w
}

func TestGetScreenshot(t *testing.T) {
	var asked []string
	h, sid, token := graphFixture(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.String())
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("X-Isola-Screenshot-Note", "cut")
		_, _ = w.Write([]byte("PNGDATA"))
	})
	w := screenshotRequest(h, sid, token, "?full_page=1&other=2")
	if w.Code != http.StatusOK || w.Body.String() != "PNGDATA" {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
	for name, want := range map[string]string{
		"Content-Type": "image/png", "Content-Length": "7", "X-Isola-Screenshot-Note": "cut", "Cache-Control": "no-store",
	} {
		if got := w.Header().Get(name); !strings.Contains(got, want) {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	screenshotRequest(h, sid, token, "")
	if w := screenshotRequest(h, sid, "wrong", ""); w.Code != http.StatusForbidden {
		t.Errorf("wrong token: %d", w.Code)
	}
	if got := strings.Join(asked, " "); got != "/screenshot.png?full_page=1 /screenshot.png" {
		t.Errorf("the sandbox was asked for %s", got)
	}
}

// An older sandbox image has no such route and answers with an upgrade error.
func TestGetScreenshotOldImage(t *testing.T) {
	h, sid, token := graphFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Bad Request", http.StatusBadRequest)
	})
	w := screenshotRequest(h, sid, token, "")
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "older sandbox image") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}
