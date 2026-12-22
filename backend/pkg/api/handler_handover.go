package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/dm0xa/isola-browser/backend/pkg/models"
)

// A handover lends a session to a person for one step an agent should not do
// itself, such as a login. The link gives control of the browser and nothing
// else, and stops working when the person says the step is done or failed.

// HandoverStatus is where a handover stands.
type HandoverStatus string

const (
	HandoverWaiting HandoverStatus = "waiting"
	HandoverDone    HandoverStatus = "done"
	HandoverFailed  HandoverStatus = "failed"
)

// Handover is a session's latest handover, open or finished.
type Handover struct {
	Token       string         `json:"token"`
	Instruction string         `json:"instruction"`
	Status      HandoverStatus `json:"status"`
}

// handoverTTL only bounds what a lost session leaves behind. A handover ends
// with the person's answer or with its session.
const handoverTTL = 24 * time.Hour

// handoverKey holds the session's Handover; it is in sessionCacheKeys.
func handoverKey(sessionID string) string { return "session:" + sessionID + ":handover" }

// handoverTokenKey maps an open link to its session. The WebSocket relay reads it.
func handoverTokenKey(token string) string { return "handover:" + token }

// StartHandover opens a handover and returns the path of its link. An earlier
// open one is replaced, and its link stops working.
func (h *Handler) StartHandover(ctx context.Context, sessionID, instruction string) (string, error) {
	h.handoverMu.Lock()
	defer h.handoverMu.Unlock()
	if old, ok := h.SessionHandover(ctx, sessionID); ok {
		_ = h.cache.Del(ctx, handoverTokenKey(old.Token))
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	ho := Handover{Token: hex.EncodeToString(raw), Instruction: instruction, Status: HandoverWaiting}
	if err := h.saveHandover(ctx, sessionID, ho); err != nil {
		return "", err
	}
	if err := h.cache.Set(ctx, handoverTokenKey(ho.Token), sessionID, handoverTTL); err != nil {
		return "", err
	}
	log.Info().Str("event_type", "session.handover_started").Str("session_id", sessionID).Msg("audit: browser handed to a person")
	return "/handover/" + ho.Token, nil
}

// SessionHandover returns the session's latest handover, if it had one.
func (h *Handler) SessionHandover(ctx context.Context, sessionID string) (Handover, bool) {
	var ho Handover
	raw, err := h.cache.Get(ctx, handoverKey(sessionID))
	if err != nil || json.Unmarshal([]byte(raw), &ho) != nil {
		return Handover{}, false
	}
	return ho, true
}

func (h *Handler) saveHandover(ctx context.Context, sessionID string, ho Handover) error {
	raw, err := json.Marshal(ho)
	if err != nil {
		return err
	}
	return h.cache.Set(ctx, handoverKey(sessionID), string(raw), handoverTTL)
}

// openHandover resolves the {token} of a link that still works, writing the
// error itself.
func (h *Handler) openHandover(w http.ResponseWriter, r *http.Request) (*models.Session, Handover, bool) {
	token := chi.URLParam(r, "token")
	sessionID, err := h.cache.Get(r.Context(), handoverTokenKey(token))
	id, parseErr := uuid.Parse(sessionID)
	if err != nil || parseErr != nil {
		respondError(w, http.StatusNotFound, "handover_closed")
		return nil, Handover{}, false
	}
	session, err := h.store.GetSession(r.Context(), id)
	if err != nil || session == nil || session.Status != models.SessionStatusRunning {
		respondError(w, http.StatusGone, "session_gone")
		return nil, Handover{}, false
	}
	ho, ok := h.SessionHandover(r.Context(), sessionID)
	if !ok || ho.Token != token || ho.Status != HandoverWaiting {
		respondError(w, http.StatusNotFound, "handover_closed")
		return nil, Handover{}, false
	}
	return session, ho, true
}

// GetHandover tells the person opening the link what to do and in which session.
func (h *Handler) GetHandover(w http.ResponseWriter, r *http.Request) {
	session, ho, ok := h.openHandover(w, r)
	if !ok {
		return
	}
	setSensitiveNoStore(w)
	respondJSON(w, http.StatusOK, map[string]any{
		"id":            session.ID.String(),
		"instruction":   ho.Instruction,
		"allowed_sites": session.AllowedSites,
		"expires_at":    session.ExpiresAt,
	})
}

// FinishHandover records the person's answer and gives the browser back.
func (h *Handler) FinishHandover(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Status HandoverStatus `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid_request_body")
		return
	}
	if req.Status != HandoverDone && req.Status != HandoverFailed {
		respondError(w, http.StatusBadRequest, "invalid_handover_status")
		return
	}
	h.handoverMu.Lock()
	defer h.handoverMu.Unlock()
	session, ho, ok := h.openHandover(w, r)
	if !ok {
		return
	}
	// The link closes first: the agent must not get the browser back while the
	// person's page can still send input.
	_ = h.cache.Del(r.Context(), handoverTokenKey(ho.Token))
	ho.Status = req.Status
	if err := h.saveHandover(r.Context(), session.ID.String(), ho); err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	log.Info().Str("event_type", "session.handover_finished").Str("session_id", session.ID.String()).
		Str("status", string(ho.Status)).Str("remote_addr", r.RemoteAddr).Msg("audit: browser handed back")
	setSensitiveNoStore(w)
	respondJSON(w, http.StatusOK, map[string]any{"status": ho.Status})
}

// PublicURL is the address of a UI path as the caller of r reaches it.
func PublicURL(r *http.Request, configuredOrigin, path string) string {
	return fmt.Sprintf("%s%s", publicAppBaseURL(r, configuredOrigin), path)
}
