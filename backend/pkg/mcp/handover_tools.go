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
	Kind        string `json:"kind,omitempty" jsonschema:"check for a captcha or another test for humans: works in every session, and password and card fields are locked for the person. Omit for sign-ins, payments and approvals"`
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
// may be typing a password, and two hands on one page do not work. It also stops
// an invited agent that was paused or removed.
func (s *Service) checkNotHandedOver(ctx context.Context, sessionID string) error {
	if s.deps.API == nil {
		return nil
	}
	if a, ok := s.guest(ctx, sessionID); ok {
		if a.Removed {
			return errRemoved
		}
		if a.Paused {
			return errPaused
		}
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
	if p.Kind != "" && p.Kind != "check" {
		return nil, nil, fmt.Errorf("kind must be check, or left out for sign-ins, payments and approvals")
	}
	instruction := strings.TrimSpace(p.Instruction)
	if utf8.RuneCountInString(instruction) > maxInstruction {
		return nil, nil, fmt.Errorf("instruction is longer than %d characters", maxInstruction)
	}
	sess, err := s.ownedRunningSession(ctx, p.SessionID)
	if err != nil {
		return nil, nil, err
	}
	sid := sess.ID.String()
	a, invited := s.guest(ctx, sid)
	check := p.Kind == "check"
	switch {
	case check:
	case invited && requireLimits(sess, "") != nil:
		return nil, nil, fmt.Errorf("only kind=check can be asked for in this session; for anything else, ask the person in your chat")
	default:
		if err := requireLimits(sess, "request_human without kind=check"); err != nil {
			return nil, nil, err
		}
	}
	req := api.HandoverRequest{Instruction: instruction, Check: check, InViewer: invited}
	if invited {
		if a.Paused {
			return nil, nil, errPaused
		}
		if _, err := s.deps.API.StartHandover(ctx, sid, req); err != nil {
			return nil, nil, err
		}
		return textResult("The request is on the person's screen. Now call wait_for_human; other tools are blocked until they answer.")
	}
	left := s.giveTime(ctx, sid)
	path, err := s.deps.API.StartHandover(ctx, sid, req)
	if err != nil {
		return nil, nil, err
	}
	limit := ""
	if !left.Unlimited {
		limit = fmt.Sprintf(" The session closes in %d minutes.", left.MinutesLeft)
	}
	if path == "" {
		return textResult("The person still has the page open and sees this request there. No new link needed. Now call wait_for_human; other tools are blocked until they press Done." + limit)
	}
	link := path
	if publicURL, ok := ctx.Value(publicURLKey{}).(func(string) string); ok {
		link = publicURL(path)
	}
	return textResult(fmt.Sprintf("Give this link to the person now, it controls the browser and opens in one browser only: %s\nThen call wait_for_human. Other tools are blocked until they press Done.%s", link, limit))
}

func (s *Service) toolWaitForHuman(ctx context.Context, _ *mcp.CallToolRequest, p *waitForHumanParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" {
		return nil, nil, fmt.Errorf("session_id is required")
	}
	wait := defaultHumanWait
	if p.TimeoutMS > 0 {
		wait = min(time.Duration(p.TimeoutMS)*time.Millisecond, maxHumanWait)
	}
	return s.waitForPerson(ctx, p.SessionID, wait)
}

// waitForPerson waits for whatever the person still has to do: end a pause,
// answer a request for control, or finish a handover.
func (s *Service) waitForPerson(ctx context.Context, sessionID string, wait time.Duration) (*mcp.CallToolResult, any, error) {
	wasPaused := false
	for deadline := time.Now().Add(wait); ; {
		// Again on each look: the session may end while the person works.
		sess, err := s.ownedRunningSession(ctx, sessionID)
		if err != nil {
			return nil, nil, err
		}
		sid := sess.ID.String()
		s.deps.API.NoteAgentSeen(ctx, sid)
		a, invited := s.guest(ctx, sid)
		ho, asked := s.deps.API.SessionHandover(ctx, sid)
		pending := ""
		switch {
		case invited && a.Paused:
			wasPaused, pending = true, "the person paused you"
		case asked && ho.Status == api.HandoverWaiting:
			pending = map[string]string{
				"unopened": "the person has not opened the link yet",
				"working":  "the person has the page open and is working on it",
				"left":     "the person opened the page and left it without finishing; if they lost it, call request_human again for a new link",
			}[s.deps.API.PersonState(ctx, sid, ho)]
		case invited && a.Ask != "":
			pending = "the person has not answered your request for control yet"
		case invited && a.Answer != "":
			if s.deps.API.TakeAgentAnswer(ctx, sid) == api.AgentAllowed {
				return s.actionResult(ctx, sid, "the person allowed it; you may act now")
			}
			return textResult("the person kept you at look only. Do not ask again unless they bring it up")
		case wasPaused:
			return s.actionResult(ctx, sid, "the person let you continue")
		case asked && ho.Status == api.HandoverDone:
			return s.actionResult(ctx, sid, "the person is done"+finishedAgo(ho))
		case asked:
			return s.actionResult(ctx, sid, "the person could not do it"+finishedAgo(ho)+"; ask them what went wrong before you try again")
		case invited:
			return s.actionResult(ctx, sid, "nothing to wait for; carry on")
		default:
			return nil, nil, fmt.Errorf("no person was asked in; call request_human first")
		}
		if time.Now().After(deadline) {
			limit := ""
			left, err := s.sessionTime(ctx, sid)
			if !invited {
				left, err = s.giveTime(ctx, sid), nil
			}
			if err == nil && !left.Unlimited {
				limit = fmt.Sprintf(", %d minutes left in the session", left.MinutesLeft)
			}
			return textResult(fmt.Sprintf("still waiting: %s%s. Call wait_for_human again", pending, limit))
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(humanPoll):
		}
	}
}

// finishedAgo is for an agent that comes back late to an answer.
func finishedAgo(ho api.Handover) string {
	if ago := time.Since(ho.FinishedAt); ago > 5*time.Second && !ho.FinishedAt.IsZero() {
		return fmt.Sprintf(" (%s ago)", ago.Round(time.Second))
	}
	return ""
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
