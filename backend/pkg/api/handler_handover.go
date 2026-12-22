package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/dm0xa/isola-browser/backend/pkg/models"
)

// A handover lends a session to a person for one step an agent should not do
// itself, such as a login or a captcha. The person gets a link. The first
// browser to open it registers a key, and that key controls the page (and nothing
// else) while a request is open. The page may stay open afterwards: the agent's
// next request then appears there without a new link.
//
// An agent that was invited into a person's own session gets no link. Its
// request shows in the viewer that person already has open.

// HandoverStatus is where a handover stands.
type HandoverStatus string

const (
	HandoverWaiting HandoverStatus = "waiting"
	HandoverDone    HandoverStatus = "done"
	HandoverFailed  HandoverStatus = "failed"
)

// HandoverRequest is what an agent asks a person to do.
type HandoverRequest struct {
	Instruction string `json:"instruction"`
	// Check marks a request that never needs a password, such as a captcha.
	// Password and card fields are locked for the person while it is open.
	Check bool `json:"check,omitempty"`
	// InViewer shows the request in the owner's viewer instead of behind a link.
	InViewer bool `json:"in_viewer,omitempty"`
}

// Handover is a session's latest handover, open or finished.
type Handover struct {
	HandoverRequest
	Token string `json:"token,omitempty"`
	// Key belongs to the browser that opened the link first; empty until then.
	Key    string         `json:"key,omitempty"`
	Status HandoverStatus `json:"status"`
	// Rev counts the requests shown behind one link.
	Rev        int       `json:"rev"`
	FinishedAt time.Time `json:"finished_at"`
}

const (
	// handoverTTL only bounds what a lost session leaves behind. A handover ends
	// with the person's answer or with its session.
	handoverTTL = 24 * time.Hour
	// handoverPageGone is how long after its last sign of life the person's page
	// counts as closed. The page keeps a request open of up to handoverHold.
	handoverPageGone = 40 * time.Second
	// agentGone is how long an agent may stay silent before the page offers the
	// person a sentence that wakes it up.
	agentGone = 60 * time.Second
)

var (
	handoverHold     = 20 * time.Second
	handoverHoldPoll = 300 * time.Millisecond
)

// handoverKey holds the session's Handover; it is in sessionCacheKeys.
func handoverKey(sessionID string) string { return "session:" + sessionID + ":handover" }

// helpSeenKey is stamped while the person's page is open; it is in sessionCacheKeys.
func helpSeenKey(sessionID string) string { return "session:" + sessionID + ":help_seen" }

// handoverLinkKey maps a link to its session. The link alone controls nothing.
func handoverLinkKey(token string) string { return "handover_link:" + token }

// handoverGrantKey exists while a request is open and its page has been claimed.
// The WebSocket relay reads it: "<session>|<rev>|check" or "<session>|<rev>|".
func handoverGrantKey(key string) string { return "handover:" + key }

func newHandoverToken() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// StartHandover opens a handover. It returns the path of the link to give to the
// person, or "" when they will see the request without one: in their viewer, or
// in the page they still have open.
func (h *Handler) StartHandover(ctx context.Context, sessionID string, req HandoverRequest) (string, error) {
	h.handoverMu.Lock()
	defer h.handoverMu.Unlock()
	old, had := h.SessionHandover(ctx, sessionID)
	ho := Handover{HandoverRequest: req, Status: HandoverWaiting, Rev: old.Rev + 1}
	link := ""
	if had && old.Key != "" {
		_ = h.cache.Del(ctx, handoverGrantKey(old.Key))
	}
	switch {
	case req.InViewer:
	case had && old.Token != "" && (old.Key == "" || h.pageOpen(ctx, sessionID)):
		ho.Token, ho.Key = old.Token, old.Key
	default:
		if old.Token != "" {
			_ = h.cache.Del(ctx, handoverLinkKey(old.Token))
		}
		var err error
		if ho.Token, err = newHandoverToken(); err != nil {
			return "", err
		}
	}
	if ho.Token != "" {
		if err := h.cache.Set(ctx, handoverLinkKey(ho.Token), sessionID, handoverTTL); err != nil {
			return "", err
		}
		if ho.Key == "" {
			link = "/handover/" + ho.Token
		}
	}
	if err := h.saveHandover(ctx, sessionID, ho); err != nil {
		return "", err
	}
	if err := h.grantHandover(ctx, sessionID, ho); err != nil {
		return "", err
	}
	log.Info().Str("event_type", "session.handover_started").Str("session_id", sessionID).
		Bool("check", req.Check).Bool("in_viewer", req.InViewer).Msg("audit: browser handed to a person")
	return link, nil
}

// grantHandover lets the claimed page control the browser.
func (h *Handler) grantHandover(ctx context.Context, sessionID string, ho Handover) error {
	if ho.Key == "" {
		return nil
	}
	guard := ""
	if ho.Check {
		guard = "check"
	}
	return h.cache.Set(ctx, handoverGrantKey(ho.Key), fmt.Sprintf("%s|%d|%s", sessionID, ho.Rev, guard), handoverTTL)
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

func (h *Handler) pageOpen(ctx context.Context, sessionID string) bool {
	return time.Since(h.stamped(ctx, helpSeenKey(sessionID))) < handoverPageGone
}

// PersonState says what is known about the person behind an open handover:
// "unopened", "working" or "left". In the viewer it is always "working".
func (h *Handler) PersonState(ctx context.Context, sessionID string, ho Handover) string {
	switch {
	case ho.InViewer:
		return "working"
	case ho.Key == "":
		return "unopened"
	case h.pageOpen(ctx, sessionID):
		return "working"
	default:
		return "left"
	}
}

var errHandoverClosed = errors.New("handover_closed")

// linkedHandover resolves a link to its running session and latest request.
func (h *Handler) linkedHandover(ctx context.Context, token string) (*models.Session, Handover, error) {
	sessionID, err := h.cache.Get(ctx, handoverLinkKey(token))
	id, parseErr := uuid.Parse(sessionID)
	if err != nil || parseErr != nil {
		return nil, Handover{}, errHandoverClosed
	}
	session, err := h.store.GetSession(ctx, id)
	if err != nil || session == nil || session.Status != models.SessionStatusRunning {
		return nil, Handover{}, errors.New("session_gone")
	}
	ho, ok := h.SessionHandover(ctx, sessionID)
	if !ok || token == "" || ho.Token != token {
		return nil, Handover{}, errHandoverClosed
	}
	return session, ho, nil
}

// claimedHandover is linkedHandover for the one browser that holds the key,
// writing the error itself.
func (h *Handler) claimedHandover(w http.ResponseWriter, r *http.Request) (*models.Session, Handover, bool) {
	session, ho, err := h.linkedHandover(r.Context(), chi.URLParam(r, "token"))
	if err != nil {
		respondHandoverError(w, err)
		return nil, Handover{}, false
	}
	if ho.Key == "" || !sameToken(ho.Key, r.Header.Get("X-Handover-Key")) {
		respondError(w, http.StatusConflict, "handover_claimed")
		return nil, Handover{}, false
	}
	return session, ho, true
}

func sameToken(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func respondHandoverError(w http.ResponseWriter, err error) {
	status := http.StatusGone
	if errors.Is(err, errHandoverClosed) {
		status = http.StatusNotFound
	}
	respondError(w, status, err.Error())
}

var handoverKeyRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ClaimHandover ties the link to the first browser that opens it. The browser
// makes up the key itself, so it can repeat the call when an answer got lost;
// any other key is refused.
func (h *Handler) ClaimHandover(w http.ResponseWriter, r *http.Request) {
	ctx, key := r.Context(), r.Header.Get("X-Handover-Key")
	if !handoverKeyRe.MatchString(key) {
		respondError(w, http.StatusBadRequest, "invalid_handover_key")
		return
	}
	h.handoverMu.Lock()
	defer h.handoverMu.Unlock()
	session, ho, err := h.linkedHandover(ctx, chi.URLParam(r, "token"))
	if err != nil {
		respondHandoverError(w, err)
		return
	}
	sid := session.ID.String()
	if ho.Key == "" {
		ho.Key = key
		if err = h.saveHandover(ctx, sid, ho); err == nil {
			err = h.grantHandover(ctx, sid, ho)
		}
		if err != nil {
			respondError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		log.Info().Str("event_type", "session.handover_opened").Str("session_id", sid).
			Str("remote_addr", r.RemoteAddr).Msg("audit: handover link opened")
	} else if !sameToken(ho.Key, key) {
		respondError(w, http.StatusConflict, "handover_claimed")
		return
	}
	h.stamp(ctx, helpSeenKey(sid))
	setSensitiveNoStore(w)
	respondJSON(w, http.StatusOK, h.handoverState(ctx, session, ho))
}

// handoverState is what the person's page shows. version changes with it.
func (h *Handler) handoverState(ctx context.Context, session *models.Session, ho Handover) map[string]any {
	seen := h.stamped(ctx, agentSeenKey(session.ID.String()))
	stalled := ho.Status != HandoverWaiting && seen.Before(ho.FinishedAt) && time.Since(seen) > agentGone
	return map[string]any{
		"id":            session.ID.String(),
		"instruction":   ho.Instruction,
		"check":         ho.Check,
		"status":        ho.Status,
		"rev":           ho.Rev,
		"agent_stalled": stalled,
		"allowed_sites": session.AllowedSites,
		"expires_at":    session.ExpiresAt,
		"version":       fmt.Sprintf("%d-%s-%t", ho.Rev, ho.Status, stalled),
	}
}

// GetHandover tells the person's page what to do and in which session. With
// ?version= it holds the answer until something changed, so that a page in a
// background tab, whose timers browsers slow down, still notices a new request.
func (h *Handler) GetHandover(w http.ResponseWriter, r *http.Request) {
	ctx, known := r.Context(), r.URL.Query().Get("version")
	if known != "" {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(handoverHold + 10*time.Second))
	}
	for deadline := time.Now().Add(handoverHold); ; {
		session, ho, ok := h.claimedHandover(w, r)
		if !ok {
			return
		}
		h.stamp(ctx, helpSeenKey(session.ID.String()))
		state := h.handoverState(ctx, session, ho)
		if known == "" || state["version"] != known || time.Now().After(deadline) {
			setSensitiveNoStore(w)
			respondJSON(w, http.StatusOK, state)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(handoverHoldPoll):
		}
	}
}

func decodeHandoverAnswer(w http.ResponseWriter, r *http.Request) (HandoverStatus, bool) {
	var req struct {
		Status HandoverStatus `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid_request_body")
		return "", false
	}
	if req.Status != HandoverDone && req.Status != HandoverFailed {
		respondError(w, http.StatusBadRequest, "invalid_handover_status")
		return "", false
	}
	return req.Status, true
}

// FinishHandover records the person's answer and gives the browser back.
func (h *Handler) FinishHandover(w http.ResponseWriter, r *http.Request) {
	status, ok := decodeHandoverAnswer(w, r)
	if !ok {
		return
	}
	h.handoverMu.Lock()
	defer h.handoverMu.Unlock()
	session, ho, ok := h.claimedHandover(w, r)
	if !ok {
		return
	}
	if ho.Status != HandoverWaiting {
		respondError(w, http.StatusNotFound, "handover_closed")
		return
	}
	sid := session.ID.String()
	h.stamp(r.Context(), helpSeenKey(sid))
	if err := h.finishHandover(r, sid, ho, status); err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	setSensitiveNoStore(w)
	respondJSON(w, http.StatusOK, map[string]any{"status": status})
}

// finishHandover needs handoverMu.
func (h *Handler) finishHandover(r *http.Request, sessionID string, ho Handover, status HandoverStatus) error {
	// The grant goes first: the agent must not get the browser back while the
	// person's page can still send input.
	if ho.Key != "" {
		_ = h.cache.Del(r.Context(), handoverGrantKey(ho.Key))
	}
	ho.Status, ho.FinishedAt = status, time.Now()
	if err := h.saveHandover(r.Context(), sessionID, ho); err != nil {
		return err
	}
	log.Info().Str("event_type", "session.handover_finished").Str("session_id", sessionID).
		Str("status", string(status)).Str("remote_addr", r.RemoteAddr).Msg("audit: browser handed back")
	return nil
}

// PublicURL is the address of a UI path as the caller of r reaches it.
func PublicURL(r *http.Request, configuredOrigin, path string) string {
	return fmt.Sprintf("%s%s", publicAppBaseURL(r, configuredOrigin), path)
}
