package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

// A person can let an AI agent into a session they opened in the viewer. They
// copy an invite code, the agent redeems it through MCP, and from then on the
// person sees the agent in the viewer and can pause or remove it. The agent
// never gets the session's own token.

const (
	inviteTTL = 5 * time.Minute
	// inviteAlphabet leaves out characters people mix up when reading.
	inviteAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
	inviteLength   = 8
)

// Errors of the agent functions the MCP tools call.
var (
	ErrInviteInvalid = errors.New("this invite code is wrong, used or older than 5 minutes; ask the person for a new one")
	errNoAgent       = errors.New("no agent in this session")
)

// AgentAccess is what an invited agent may do in a session. Only sessions with
// an invited agent have one: an agent has full use of a session it created.
type AgentAccess struct {
	Caller string `json:"caller"`
	// Act allows input and navigation; without it the agent only looks.
	Act    bool `json:"act"`
	Paused bool `json:"paused,omitempty"`
	// Ask is the agent's open request for control, with its reason.
	Ask string `json:"ask,omitempty"`
	// Answer to the last Ask: allowed or denied, until the agent has read it.
	Answer string `json:"answer,omitempty"`
	// JoinedAt (Unix ms) bounds what the agent may read of the network log.
	JoinedAt int64 `json:"joined_at"`
	// Removed keeps the caller, so it can be told that it was removed.
	Removed bool `json:"removed,omitempty"`
}

const (
	AgentAllowed = "allowed"
	AgentDenied  = "denied"
)

type agentInvite struct {
	SessionID string `json:"session_id"`
	Act       bool   `json:"act"`
	ExpiresAt int64  `json:"expires_at"`
}

// These are all in sessionCacheKeys, except inviteKey, which lives 5 minutes.
func agentKey(sessionID string) string         { return "session:" + sessionID + ":agent" }
func agentToolKey(sessionID string) string     { return "session:" + sessionID + ":agent_tool" }
func agentSeenKey(sessionID string) string     { return "session:" + sessionID + ":agent_seen" }
func personTouchKey(sessionID string) string   { return "session:" + sessionID + ":person_touch" }
func sessionInviteKey(sessionID string) string { return "session:" + sessionID + ":invite" }
func mcpOwnerKey(sessionID string) string      { return "session:" + sessionID + ":mcp_owner" }
func inviteKey(code string) string             { return "invite:" + code }

func newInviteCode() (string, error) {
	var sb strings.Builder
	buf := make([]byte, 1)
	for sb.Len() < inviteLength {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		// Bytes past the last whole multiple would make early letters likelier.
		if n := int(buf[0]); n < 256/len(inviteAlphabet)*len(inviteAlphabet) {
			sb.WriteByte(inviteAlphabet[n%len(inviteAlphabet)])
		}
	}
	return sb.String(), nil
}

// normalizeInvite accepts a code as people paste it: any case, with or without
// the dash.
func normalizeInvite(code string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(inviteAlphabet, r) {
			return r
		}
		return -1
	}, strings.ToUpper(code))
}

// Agent returns the record of the agent invited to a session, if there is one.
func (h *Handler) Agent(ctx context.Context, sessionID string) (AgentAccess, bool) {
	var a AgentAccess
	raw, err := h.cache.Get(ctx, agentKey(sessionID))
	if err != nil || json.Unmarshal([]byte(raw), &a) != nil {
		return AgentAccess{}, false
	}
	return a, true
}

func (h *Handler) saveAgent(ctx context.Context, sessionID string, a AgentAccess) error {
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return h.cache.Set(ctx, agentKey(sessionID), string(raw), 0)
}

// updateAgent changes the record of an agent that is still in the session.
func (h *Handler) updateAgent(ctx context.Context, sessionID string, change func(*AgentAccess)) (AgentAccess, error) {
	h.agentMu.Lock()
	defer h.agentMu.Unlock()
	a, ok := h.Agent(ctx, sessionID)
	if !ok || a.Removed {
		return AgentAccess{}, errNoAgent
	}
	change(&a)
	return a, h.saveAgent(ctx, sessionID, a)
}

func (h *Handler) dropInvite(ctx context.Context, sessionID string) {
	if code, err := h.cache.Get(ctx, sessionInviteKey(sessionID)); err == nil {
		_ = h.cache.Del(ctx, inviteKey(code), sessionInviteKey(sessionID))
	}
}

func (h *Handler) openInvite(ctx context.Context, sessionID string) (string, agentInvite, bool) {
	code, err := h.cache.Get(ctx, sessionInviteKey(sessionID))
	if err != nil {
		return "", agentInvite{}, false
	}
	var inv agentInvite
	raw, err := h.cache.Get(ctx, inviteKey(code))
	if err != nil || json.Unmarshal([]byte(raw), &inv) != nil || inv.SessionID != sessionID {
		return "", agentInvite{}, false
	}
	return code, inv, true
}

// JoinWithInvite redeems a code for caller. A code works once.
func (h *Handler) JoinWithInvite(ctx context.Context, code, caller string) (string, AgentAccess, error) {
	h.agentMu.Lock()
	defer h.agentMu.Unlock()
	code = normalizeInvite(code)
	var inv agentInvite
	raw, err := h.cache.Get(ctx, inviteKey(code))
	if err != nil || json.Unmarshal([]byte(raw), &inv) != nil {
		return "", AgentAccess{}, ErrInviteInvalid
	}
	_ = h.cache.Del(ctx, inviteKey(code), sessionInviteKey(inv.SessionID))
	if _, err := h.cache.Get(ctx, controlTokenKey(inv.SessionID)); err != nil {
		return "", AgentAccess{}, ErrInviteInvalid
	}
	a := AgentAccess{Caller: caller, Act: inv.Act, JoinedAt: time.Now().UnixMilli()}
	// The limits go in before the ownership: never a moment with full access.
	if err := h.saveAgent(ctx, inv.SessionID, a); err != nil {
		return "", AgentAccess{}, err
	}
	if err := h.cache.Set(ctx, mcpOwnerKey(inv.SessionID), caller, 0); err != nil {
		return "", AgentAccess{}, err
	}
	_ = h.cache.Del(ctx, agentToolKey(inv.SessionID))
	log.Info().Str("event_type", "session.agent_joined").Str("session_id", inv.SessionID).
		Str("caller", caller).Bool("act", a.Act).Msg("audit: invited agent joined")
	return inv.SessionID, a, nil
}

// AskForControl puts a look-only agent's request in front of the person.
func (h *Handler) AskForControl(ctx context.Context, sessionID, reason string) error {
	_, err := h.updateAgent(ctx, sessionID, func(a *AgentAccess) { a.Ask, a.Answer = reason, "" })
	return err
}

// TakeAgentAnswer returns the person's answer to the last request, once.
func (h *Handler) TakeAgentAnswer(ctx context.Context, sessionID string) string {
	answer := ""
	_, _ = h.updateAgent(ctx, sessionID, func(a *AgentAccess) { answer, a.Answer = a.Answer, "" })
	return answer
}

// NoteAgentTool records what the invited agent did last, for the viewer.
func (h *Handler) NoteAgentTool(ctx context.Context, sessionID, tool string) {
	_ = h.cache.Set(ctx, agentToolKey(sessionID), tool+" "+strconv.FormatInt(time.Now().UnixMilli(), 10), 0)
}

// NoteAgentSeen records that an agent is at work in the session.
func (h *Handler) NoteAgentSeen(ctx context.Context, sessionID string) {
	h.stamp(ctx, agentSeenKey(sessionID))
}

// PersonTouchedAt is when the person last clicked or typed in the viewer.
func (h *Handler) PersonTouchedAt(ctx context.Context, sessionID string) time.Time {
	return h.stamped(ctx, personTouchKey(sessionID))
}

func (h *Handler) stamp(ctx context.Context, key string) {
	_ = h.cache.Set(ctx, key, strconv.FormatInt(time.Now().UnixMilli(), 10), handoverTTL)
}

// stamped is the zero time when the key was never stamped.
func (h *Handler) stamped(ctx context.Context, key string) time.Time {
	raw, err := h.cache.Get(ctx, key)
	ms, parseErr := strconv.ParseInt(raw, 10, 64)
	if err != nil || parseErr != nil {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// mcpEnabled matches the conditions under which the MCP endpoint is mounted.
func (h *Handler) mcpEnabled() bool { return h.cfg.MCPEnabled && len(h.cfg.MCPTokens) > 0 }

// InviteAgent handles POST /api/sessions/{id}/agent/invite. A new code replaces
// an unused one.
func (h *Handler) InviteAgent(w http.ResponseWriter, r *http.Request) {
	session, ok := h.ownedRunningSession(w, r)
	if !ok {
		return
	}
	if !h.mcpEnabled() {
		respondError(w, http.StatusConflict, "mcp_disabled")
		return
	}
	var req struct {
		Act bool `json:"act"`
	}
	if err := decodeJSON(r, &req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid_request_body")
		return
	}
	ctx, sid := r.Context(), session.ID.String()
	h.agentMu.Lock()
	defer h.agentMu.Unlock()
	if a, ok := h.Agent(ctx, sid); ok && !a.Removed {
		respondError(w, http.StatusConflict, "agent_connected")
		return
	}
	h.dropInvite(ctx, sid)
	code, err := newInviteCode()
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	expires := time.Now().Add(inviteTTL)
	raw, _ := json.Marshal(agentInvite{SessionID: sid, Act: req.Act, ExpiresAt: expires.UnixMilli()})
	if h.cache.Set(ctx, inviteKey(code), string(raw), inviteTTL) != nil ||
		h.cache.Set(ctx, sessionInviteKey(sid), code, inviteTTL) != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	log.Info().Str("event_type", "session.agent_invited").Str("session_id", sid).Bool("act", req.Act).
		Str("remote_addr", r.RemoteAddr).Msg("audit: agent invite created")
	setSensitiveNoStore(w)
	respondJSON(w, http.StatusOK, map[string]any{"code": formatInvite(code), "expires_at": expires.UTC()})
}

func formatInvite(code string) string {
	return fmt.Sprintf("%s-%s", code[:inviteLength/2], code[inviteLength/2:])
}

// agentStatus is what the viewer shows about the agent.
type agentStatus struct {
	State           string     `json:"state"` // none, invited or connected
	Act             bool       `json:"act"`
	Paused          bool       `json:"paused"`
	Ask             string     `json:"ask,omitempty"`
	Help            string     `json:"help,omitempty"`
	LastTool        string     `json:"last_tool,omitempty"`
	LastToolAt      *time.Time `json:"last_tool_at,omitempty"`
	InviteExpiresAt *time.Time `json:"invite_expires_at,omitempty"`
}

func (h *Handler) agentStatus(ctx context.Context, sessionID string) agentStatus {
	st := agentStatus{State: "none"}
	if a, ok := h.Agent(ctx, sessionID); ok && !a.Removed {
		st.State, st.Act, st.Paused, st.Ask = "connected", a.Act, a.Paused, a.Ask
		if ho, ok := h.SessionHandover(ctx, sessionID); ok && ho.InViewer && ho.Status == HandoverWaiting {
			st.Help = ho.Instruction
		}
		if raw, err := h.cache.Get(ctx, agentToolKey(sessionID)); err == nil {
			tool, at, _ := strings.Cut(raw, " ")
			if ms, err := strconv.ParseInt(at, 10, 64); err == nil {
				t := time.UnixMilli(ms).UTC()
				st.LastTool, st.LastToolAt = tool, &t
			}
		}
		return st
	}
	if _, inv, ok := h.openInvite(ctx, sessionID); ok {
		t := time.UnixMilli(inv.ExpiresAt).UTC()
		st.State, st.Act, st.InviteExpiresAt = "invited", inv.Act, &t
	}
	return st
}

func (h *Handler) respondAgentStatus(w http.ResponseWriter, r *http.Request, sessionID string) {
	setSensitiveNoStore(w)
	respondJSON(w, http.StatusOK, h.agentStatus(r.Context(), sessionID))
}

// GetAgent handles GET /api/sessions/{id}/agent.
func (h *Handler) GetAgent(w http.ResponseWriter, r *http.Request) {
	if session, ok := h.ownedRunningSession(w, r); ok {
		h.respondAgentStatus(w, r, session.ID.String())
	}
}

// UpdateAgent handles PATCH /api/sessions/{id}/agent: pause or continue, and
// allow or refuse control. Setting act answers an open request.
func (h *Handler) UpdateAgent(w http.ResponseWriter, r *http.Request) {
	session, ok := h.ownedRunningSession(w, r)
	if !ok {
		return
	}
	var req struct {
		Paused *bool `json:"paused"`
		Act    *bool `json:"act"`
	}
	if err := decodeJSON(r, &req); err != nil || (req.Paused == nil && req.Act == nil) {
		respondError(w, http.StatusBadRequest, "invalid_request_body")
		return
	}
	sid := session.ID.String()
	a, err := h.updateAgent(r.Context(), sid, func(a *AgentAccess) {
		if req.Paused != nil {
			a.Paused = *req.Paused
		}
		if req.Act != nil {
			a.Act = *req.Act
			if a.Ask != "" {
				a.Ask, a.Answer = "", AgentDenied
				if a.Act {
					a.Answer = AgentAllowed
				}
			}
		}
	})
	if err != nil {
		respondError(w, http.StatusNotFound, "no_agent")
		return
	}
	log.Info().Str("event_type", "session.agent_changed").Str("session_id", sid).Str("caller", a.Caller).
		Bool("act", a.Act).Bool("paused", a.Paused).Str("remote_addr", r.RemoteAddr).Msg("audit: agent access changed")
	h.respondAgentStatus(w, r, sid)
}

// RemoveAgent handles DELETE /api/sessions/{id}/agent. It also cancels an
// unused invite.
func (h *Handler) RemoveAgent(w http.ResponseWriter, r *http.Request) {
	session, ok := h.ownedRunningSession(w, r)
	if !ok {
		return
	}
	ctx, sid := r.Context(), session.ID.String()
	h.agentMu.Lock()
	h.dropInvite(ctx, sid)
	a, connected := h.Agent(ctx, sid)
	connected = connected && !a.Removed
	if connected {
		_ = h.cache.Del(ctx, mcpOwnerKey(sid), agentToolKey(sid))
		if err := h.saveAgent(ctx, sid, AgentAccess{Caller: a.Caller, Removed: true}); err != nil {
			h.agentMu.Unlock()
			respondError(w, http.StatusInternalServerError, "internal_error")
			return
		}
	}
	h.agentMu.Unlock()
	if connected {
		h.handoverMu.Lock()
		_ = h.cache.Del(ctx, handoverKey(sid))
		h.handoverMu.Unlock()
		log.Info().Str("event_type", "session.agent_removed").Str("session_id", sid).Str("caller", a.Caller).
			Str("remote_addr", r.RemoteAddr).Msg("audit: agent removed")
	}
	h.respondAgentStatus(w, r, sid)
}

// FinishAgentHelp handles POST /api/sessions/{id}/agent/help: the person did, or
// could not do, what the invited agent asked for.
func (h *Handler) FinishAgentHelp(w http.ResponseWriter, r *http.Request) {
	session, ok := h.ownedRunningSession(w, r)
	if !ok {
		return
	}
	status, ok := decodeHandoverAnswer(w, r)
	if !ok {
		return
	}
	sid := session.ID.String()
	h.handoverMu.Lock()
	defer h.handoverMu.Unlock()
	ho, found := h.SessionHandover(r.Context(), sid)
	if !found || !ho.InViewer || ho.Status != HandoverWaiting {
		respondError(w, http.StatusNotFound, "handover_closed")
		return
	}
	if err := h.finishHandover(r, sid, ho, status); err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	h.respondAgentStatus(w, r, sid)
}
