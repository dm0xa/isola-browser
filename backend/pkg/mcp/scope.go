package mcp

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog/log"

	"github.com/dm0xa/isola-browser/backend/pkg/api"
	"github.com/dm0xa/isola-browser/backend/pkg/config"
)

// An MCP token reaches only the sessions it created or was handed with
// attach_session. Sessions people start in the UI stay out of an agent's
// reach, including one steered by a hostile page.

type callerKey struct{}

// tokenFingerprint identifies a bearer token in ownership records and audit
// logs without storing or logging the token itself.
func tokenFingerprint(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:8])
}

func callerFromContext(ctx context.Context) string {
	c, _ := ctx.Value(callerKey{}).(string)
	return c
}

func mcpOwnerKey(sessionID string) string {
	return "session:" + sessionID + ":mcp_owner"
}

func (s *Service) claimSession(ctx context.Context, sessionID string) error {
	return s.deps.Cache.Set(ctx, mcpOwnerKey(sessionID), callerFromContext(ctx), 0)
}

// ownsSession: a missing record means the session was never handed to MCP.
func (s *Service) ownsSession(ctx context.Context, sessionID string) bool {
	owner, err := s.deps.Cache.Get(ctx, mcpOwnerKey(sessionID))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(owner), []byte(callerFromContext(ctx))) == 1
}

type attachSessionParams struct {
	SessionID    string `json:"session_id"`
	SessionToken string `json:"session_token" jsonschema:"The session's control token (from POST /api/sessions or the viewer); proves the person handing it over owns it"`
}

func (s *Service) toolAttachSession(ctx context.Context, _ *mcp.CallToolRequest, p *attachSessionParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" || p.SessionToken == "" {
		return nil, nil, fmt.Errorf("session_id and session_token are required")
	}
	id, err := parseUUID(p.SessionID)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid session_id")
	}
	sid := id.String()
	want, err := s.deps.Cache.Get(ctx, controlTokenKey(sid))
	if err != nil || want == "" || subtle.ConstantTimeCompare([]byte(want), []byte(p.SessionToken)) != 1 {
		return nil, nil, fmt.Errorf("session not found or token does not match")
	}
	if err := s.claimSession(ctx, sid); err != nil {
		return nil, nil, err
	}
	_ = s.deps.Store.UpdateLastActivity(ctx, id)
	return s.actionResult(ctx, sid, "attached "+sid)
}

// checkNavigationURL normalizes a scheme-less URL the way create_session does
// and applies the same public-address rule. The sandbox firewall also blocks
// private ranges, but only when the container's PID 1 is root.
func (s *Service) checkNavigationURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = "https://" + u
	}
	if s.deps.Cfg != nil && s.deps.Cfg.DisableURLValidation {
		return u, nil
	}
	if err := api.ValidateNavigationURL(u); err != nil {
		return "", fmt.Errorf("url rejected: %v", err)
	}
	return u, nil
}

// checkSessionURL is checkNavigationURL plus the session's own site limits. The
// sandbox enforces those too, but silently: the page just stays where it was.
func (s *Service) checkSessionURL(ctx context.Context, sessionID, raw string) (string, error) {
	u, err := s.checkNavigationURL(raw)
	if err != nil {
		return "", err
	}
	id, err := parseUUID(sessionID)
	if err != nil {
		return "", fmt.Errorf("invalid session_id")
	}
	sess, err := s.deps.Store.GetSession(ctx, id)
	if err != nil || sess == nil {
		return "", fmt.Errorf("session not found")
	}
	if !config.SiteAllowed(sess.AllowedSites, u) {
		return "", fmt.Errorf("url rejected: this session may only open %s", strings.Join(sess.AllowedSites, ", "))
	}
	return u, nil
}

// auditMiddleware logs every tool call: what ran, on which session and URL,
// for whom, how long it took and whether it failed. Typed text, cookies,
// headers, storage and tokens are never logged.
func auditMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		start := time.Now()
		res, err := next(ctx, method, req)

		ev := log.Info()
		if err != nil {
			ev = log.Warn().Err(err)
		} else if r, ok := res.(*mcp.CallToolResult); ok && r.IsError {
			ev = log.Warn().Str("tool_error", firstText(r))
		}
		if p, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && p != nil {
			ev = ev.Str("tool", p.Name)
			var args struct {
				SessionID string `json:"session_id"`
				URL       string `json:"url"`
				Ref       string `json:"ref"`
				Key       string `json:"key"`
				Action    string `json:"action"`
				Host      string `json:"host"`
			}
			_ = json.Unmarshal(p.Arguments, &args)
			for k, v := range map[string]string{
				"session_id": args.SessionID, "url": args.URL, "ref": args.Ref,
				"key": args.Key, "action": args.Action, "host": args.Host,
			} {
				if v != "" {
					ev = ev.Str(k, v)
				}
			}
		}
		ev.Str("event_type", "mcp.tool_call").
			Str("caller", callerFromContext(ctx)).
			Str("remote_addr", clientAddrFromContext(ctx)).
			Int64("duration_ms", time.Since(start).Milliseconds()).
			Msg("audit: mcp tool call")
		return res, err
	}
}

func firstText(r *mcp.CallToolResult) string {
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			if len(t.Text) > 200 {
				return t.Text[:200]
			}
			return t.Text
		}
	}
	return ""
}
