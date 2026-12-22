package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/dm0xa/isola-browser/backend/pkg/config"
	"github.com/dm0xa/isola-browser/backend/pkg/models"
	"github.com/dm0xa/isola-browser/backend/pkg/store"
)

func seedShare(t *testing.T, h *Handler, token string, ttl time.Duration) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	exp := time.Now().Add(ttl)
	h.store.RestoreSession(&models.Session{ID: id, Status: models.SessionStatusRunning, CreatedAt: time.Now(), ExpiresAt: &exp})
	h.cache.Set(ctx, controlTokenKey(id.String()), "owner-"+id.String(), time.Hour)
	h.cache.Set(ctx, shareTokenKey(token), id.String(), ttl)
	h.cache.HSet(ctx, shareMetaKey(token), "created_at", time.Now().Format(time.RFC3339), "expires_at", exp.Format(time.RFC3339))
	h.cache.Expire(ctx, shareMetaKey(token), ttl)
	h.cache.SAdd(ctx, sessionSharesKey(id.String()), token)
	h.cache.Expire(ctx, sessionSharesKey(id.String()), ttl)
	return id
}

func ownerRequest(method string, id uuid.UUID, shareToken string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", id.String())
	rctx.URLParams.Add("token", shareToken)
	r := httptest.NewRequest(method, "/", nil)
	r.Header.Set("X-Session-Token", "owner-"+id.String())
	return r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rctx))
}

// A share link lives as long as its session, so extending one extends the other.
func TestExtendSessionExtendsShares(t *testing.T) {
	h := newTestHandler(t, &config.Config{SessionTimer: true, SessionMaxMin: 60, SessionExtendMin: 10})
	id := seedShare(t, h, "tok", 200*time.Millisecond)

	w := httptest.NewRecorder()
	h.ExtendSession(w, ownerRequest(http.MethodPatch, id, ""))
	if w.Code != http.StatusOK {
		t.Fatalf("extend status = %d: %s", w.Code, w.Body)
	}
	time.Sleep(300 * time.Millisecond)

	ctx := context.Background()
	if _, err := h.cache.Get(ctx, shareTokenKey("tok")); err != nil {
		t.Errorf("share link expired at the session's old deadline: %v", err)
	}
	if got, _ := h.cache.SMembers(ctx, sessionSharesKey(id.String())); len(got) != 1 {
		t.Errorf("listed shares = %v, want one", got)
	}
	meta, _ := h.cache.HGetAll(ctx, shareMetaKey("tok"))
	if exp, _ := time.Parse(time.RFC3339, meta["expires_at"]); time.Until(exp) < 5*time.Minute {
		t.Errorf("share expires_at = %q, want the extended deadline", meta["expires_at"])
	}
}

// Owning one session must not let a caller revoke another session's share link.
func TestRevokeShareRejectsForeignToken(t *testing.T) {
	h := newTestHandler(t, &config.Config{})
	seedShare(t, h, "victim", time.Minute)
	other := seedShare(t, h, "mine", time.Minute)

	w := httptest.NewRecorder()
	h.RevokeShare(w, ownerRequest(http.MethodDelete, other, "victim"))

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
	if _, err := h.cache.Get(context.Background(), shareTokenKey("victim")); store.IsKeyNotFound(err) {
		t.Error("another session's share link was revoked")
	}
}
