package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dm0xa/isola-browser/backend/pkg/api"
	"github.com/dm0xa/isola-browser/backend/pkg/config"
	"github.com/dm0xa/isola-browser/backend/pkg/models"
)

const (
	maxInstruction = 500
	// personMinutes is how much time a person should at least find on the clock.
	personMinutes = 10
	// The wait stays below what MCP clients commonly allow one call.
	defaultHumanWait = 50 * time.Second
	maxHumanWait     = 2 * time.Minute
)

var humanPoll = 500 * time.Millisecond

type requestHumanParams struct {
	SessionID   string `json:"session_id"`
	Instruction string `json:"instruction" jsonschema:"What the person should do, in one or two sentences, e.g. 'Sign in to shop.example, then press Done' (max 500 characters)"`
}

type waitForHumanParams struct {
	SessionID string `json:"session_id"`
	TimeoutMS int    `json:"timeout_ms,omitempty" jsonschema:"How long to wait in this call (default 50000, max 120000)"`
}

// requireLimits refuses what involves a person's login unless the session
// checks certificates and is held to a list of sites. A hostile session loads
// pages with forged certificates on purpose.
func requireLimits(sess *models.Session, what string) error {
	if sess.Mode != config.ModeRestricted || len(sess.AllowedSites) == 0 {
		return fmt.Errorf("%s needs a session created with mode=restricted and allowed_sites; create a new session with both", what)
	}
	return nil
}

// checkNotHandedOver keeps the agent out while a person has the browser: they
// may be typing a password, and two hands on one page do not work.
func (s *Service) checkNotHandedOver(ctx context.Context, sessionID string) error {
	if s.deps.API == nil {
		return nil
	}
	if ho, ok := s.deps.API.SessionHandover(ctx, sessionID); ok && ho.Status == api.HandoverWaiting {
		return fmt.Errorf("a person has the browser now; call wait_for_human until they are done")
	}
	return nil
}

func (s *Service) toolRequestHuman(ctx context.Context, _ *mcp.CallToolRequest, p *requestHumanParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" || strings.TrimSpace(p.Instruction) == "" {
		return nil, nil, fmt.Errorf("session_id and instruction are required")
	}
	instruction := strings.TrimSpace(p.Instruction)
	if utf8.RuneCountInString(instruction) > maxInstruction {
		return nil, nil, fmt.Errorf("instruction is longer than %d characters", maxInstruction)
	}
	sess, err := s.ownedRunningSession(ctx, p.SessionID)
	if err != nil {
		return nil, nil, err
	}
	if err := requireLimits(sess, "request_human"); err != nil {
		return nil, nil, err
	}
	sid := sess.ID.String()
	left := s.giveTime(ctx, sid)
	path, err := s.deps.API.StartHandover(ctx, sid, instruction)
	if err != nil {
		return nil, nil, err
	}
	link := path
	if publicURL, ok := ctx.Value(publicURLKey{}).(func(string) string); ok {
		link = publicURL(path)
	}
	limit := ""
	if !left.Unlimited {
		limit = fmt.Sprintf(" The session closes in %d minutes.", left.MinutesLeft)
	}
	return textResult(fmt.Sprintf("Give this link to the person now, it controls the browser: %s\nThen call wait_for_human. Other tools are blocked until they press Done.%s", link, limit))
}

func (s *Service) toolWaitForHuman(ctx context.Context, _ *mcp.CallToolRequest, p *waitForHumanParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" {
		return nil, nil, fmt.Errorf("session_id is required")
	}
	wait := defaultHumanWait
	if p.TimeoutMS > 0 {
		wait = min(time.Duration(p.TimeoutMS)*time.Millisecond, maxHumanWait)
	}
	for deadline := time.Now().Add(wait); ; {
		// Again on each look: the session may end while the person works.
		sess, err := s.ownedRunningSession(ctx, p.SessionID)
		if err != nil {
			return nil, nil, err
		}
		sid := sess.ID.String()
		ho, ok := s.deps.API.SessionHandover(ctx, sid)
		if !ok {
			return nil, nil, fmt.Errorf("no person was asked in; call request_human first")
		}
		switch ho.Status {
		case api.HandoverDone:
			return s.actionResult(ctx, sid, "the person is done")
		case api.HandoverFailed:
			return s.actionResult(ctx, sid, "the person could not do it; ask them what went wrong before you try again")
		}
		if time.Now().After(deadline) {
			left := s.giveTime(ctx, sid)
			if left.Unlimited {
				return textResult("still waiting for the person; call wait_for_human again")
			}
			return textResult(fmt.Sprintf("still waiting for the person, %d minutes left in the session; call wait_for_human again", left.MinutesLeft))
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(humanPoll):
		}
	}
}

// giveTime extends the session until a person has personMinutes, or as far as
// the server's maximum allows.
func (s *Service) giveTime(ctx context.Context, sessionID string) timeLeft {
	left, err := s.sessionTime(ctx, sessionID)
	for err == nil && !left.Unlimited && left.CanExtend && left.MinutesLeft < personMinutes {
		if s.extendSession(ctx, sessionID) != nil {
			break
		}
		before := left.MinutesLeft
		if left, err = s.sessionTime(ctx, sessionID); left.MinutesLeft <= before {
			break
		}
	}
	return left
}
