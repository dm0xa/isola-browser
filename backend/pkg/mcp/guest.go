package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dm0xa/isola-browser/backend/pkg/api"
)

// A guest is an agent a person invited into their own session. It uses the same
// tools as an agent in a session of its own, within what the person allowed, and
// it steps aside while the person uses the page.

var (
	errRemoved  = errors.New("the person ended your access to this session. Do not retry; if you still need it, ask them for a new invite")
	errPaused   = errors.New("the person paused you; call wait_for_human until they let you continue")
	errLookOnly = errors.New("you may only look at this session; to click, type or open pages, call request_control with the reason")
	errNotYours = errors.New("this is not available in a session you were invited to; ask the person to do it")
)

type access int

const (
	accessNever access = iota // the zero value: a tool nobody listed is refused
	accessLook
	accessAct
	accessTalk // to the person: allowed even while the agent may not touch the page
)

// guestTools says what each tool needs in a session the agent was invited to.
// tabs, session_time and a full-page screenshot also change things; they check
// for that themselves.
var guestTools = map[string]access{
	"inspect_session": accessLook, "snapshot": accessLook, "screenshot": accessLook, "read_page": accessLook,
	"get_links": accessLook, "wait_for": accessLook, "get_network": accessLook, "get_headers": accessLook,
	"get_posture": accessLook, "get_redirects": accessLook, "get_trackers": accessLook, "resource_graph": accessLook,
	"host_intel": accessLook, "tabs": accessLook, "session_time": accessLook,

	"navigate": accessAct, "click": accessAct, "hover": accessAct, "fill_form": accessAct, "type": accessAct,
	"press_key": accessAct, "scroll": accessAct, "history": accessAct, "probe_host": accessAct,

	"wait_for_human": accessTalk, "request_human": accessTalk, "request_control": accessTalk,

	"set_session_data": accessNever, "close_session": accessNever,
}

// toolCall travels with one tools/call: which tool it is, and how long it waited
// for the person.
type toolCall struct {
	name   string
	waited atomic.Int64
}

type toolCallKey struct{}

func toolCallFrom(ctx context.Context) *toolCall {
	c, _ := ctx.Value(toolCallKey{}).(*toolCall)
	return c
}

// guest returns the invitation the caller holds for a session. ok is false in a
// session the agent created itself.
func (s *Service) guest(ctx context.Context, sessionID string) (api.AgentAccess, bool) {
	if s.deps.API == nil {
		return api.AgentAccess{}, false
	}
	a, ok := s.deps.API.Agent(ctx, sessionID)
	return a, ok && a.Caller == callerFromContext(ctx)
}

// checkGuest applies the invitation to the running tool. Every tool resolves its
// session through ownedRunningSession, which calls this.
func (s *Service) checkGuest(ctx context.Context, sessionID string) error {
	if _, ok := s.guest(ctx, sessionID); !ok {
		return nil
	}
	need, call := accessNever, toolCallFrom(ctx)
	if call != nil {
		need = guestTools[call.name]
	}
	switch need {
	case accessTalk:
		return nil
	case accessLook:
		return s.checkNotHandedOver(ctx, sessionID)
	case accessAct:
		return s.requireAct(ctx, sessionID)
	default:
		return errNotYours
	}
}

const (
	// personIdle is how long the person must have left the page alone before a
	// guest acts on it again.
	personIdle = 5 * time.Second
	// maxPersonWait bounds that wait inside one call.
	maxPersonWait = 30 * time.Second
)

// requireAct lets a guest change the page only with the person's permission and
// not while they are using the page themselves.
func (s *Service) requireAct(ctx context.Context, sessionID string) error {
	start := time.Now()
	for {
		a, ok := s.guest(ctx, sessionID)
		if !ok {
			return nil
		}
		// Again on each round: the person may pause or remove the agent meanwhile.
		if err := s.checkNotHandedOver(ctx, sessionID); err != nil {
			return err
		}
		if !a.Act {
			return errLookOnly
		}
		idle := time.Since(s.deps.API.PersonTouchedAt(ctx, sessionID))
		if idle >= personIdle {
			return nil
		}
		if time.Since(start) > maxPersonWait {
			return fmt.Errorf("the person is still using the page; nothing was done. Try again in a moment, and look at the page first")
		}
		s.deps.API.NoteAgentTool(ctx, sessionID, "waiting")
		wait := min(personIdle-idle, humanPoll)
		if call := toolCallFrom(ctx); call != nil {
			call.waited.Add(int64(wait))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// guestMiddleware tells the tools which of them is running, keeps the viewer up
// to date about the agent, and adds a note when the agent had to wait.
func (s *Service) guestMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		p, ok := req.GetParams().(*mcp.CallToolParamsRaw)
		if method != "tools/call" || !ok || p == nil {
			return next(ctx, method, req)
		}
		call := &toolCall{name: p.Name}
		ctx = context.WithValue(ctx, toolCallKey{}, call)
		var args struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(p.Arguments, &args)
		sid := ""
		if id, err := parseUUID(args.SessionID); err == nil && s.deps.API != nil && s.ownsSession(ctx, id.String()) {
			sid = id.String()
			s.deps.API.NoteAgentSeen(ctx, sid)
		}
		res, err := next(ctx, method, req)
		if sid == "" {
			return res, err
		}
		r, ok := res.(*mcp.CallToolResult)
		if _, guest := s.guest(ctx, sid); !guest || !ok || r == nil {
			return res, err
		}
		if !r.IsError {
			s.deps.API.NoteAgentTool(ctx, sid, p.Name)
		}
		if waited := time.Duration(call.waited.Load()).Round(time.Second); waited > 0 && !r.IsError {
			r.Content = append(r.Content, &mcp.TextContent{Text: fmt.Sprintf(
				"The person was using the page, so this waited %d seconds first. They may have changed something.", int(waited.Seconds()))})
		}
		return res, err
	}
}

// sinceJoined limits a guest to the network traffic of its own time in the
// session. What the person did before the invitation is not its business.
func (s *Service) sinceJoined(ctx context.Context, sessionID, path string) (string, string) {
	a, ok := s.guest(ctx, sessionID)
	if !ok {
		return path, ""
	}
	u, err := url.Parse(path)
	if err != nil {
		return path, ""
	}
	switch u.Path {
	case "/network", "/posture", "/trackers", "/graph.png":
	default:
		return path, ""
	}
	since := strconv.FormatInt(a.JoinedAt, 10)
	q := u.Query()
	q.Set("since", since)
	u.RawQuery = q.Encode()
	return u.String(), since
}

// checkSince fails when the sandbox image is too old to know the limit: it would
// have answered with everything.
func checkSince(resp *http.Response, since string) error {
	if since != "" && resp.StatusCode < 300 && resp.Header.Get("X-Isola-Since") != since {
		return fmt.Errorf("this session's browser image is too old to share its network log with an invited agent; the person can update the image")
	}
	return nil
}

// --- attach_session -----------------------------------------------------------

type attachSessionParams struct {
	Invite string `json:"invite" jsonschema:"The invite code the person gave you, e.g. K7QM-42XD"`
}

func (s *Service) toolAttachSession(ctx context.Context, _ *mcp.CallToolRequest, p *attachSessionParams) (*mcp.CallToolResult, any, error) {
	if p == nil || strings.TrimSpace(p.Invite) == "" {
		return nil, nil, fmt.Errorf("invite is required; the person gets one from 'Invite an agent' in the viewer's menu")
	}
	sid, a, err := s.deps.API.JoinWithInvite(ctx, p.Invite, callerFromContext(ctx))
	if err != nil {
		return nil, nil, err
	}
	id, err := parseUUID(sid)
	if err != nil {
		return nil, nil, err
	}
	s.deps.API.NoteAgentSeen(ctx, sid)
	_ = s.deps.Store.UpdateLastActivity(ctx, id)
	may := "you may look and act"
	if !a.Act {
		may = "look only; to click, type or open pages, ask with request_control"
	}
	return s.actionResult(ctx, sid, fmt.Sprintf("joined the person's session, session_id %s. %s. It is their browser and they may use it at the same time", sid, may))
}

// --- request_control ----------------------------------------------------------

type requestControlParams struct {
	SessionID string `json:"session_id"`
	Reason    string `json:"reason" jsonschema:"What you want to do on the page, in one sentence; the person reads it (max 200 characters)"`
}

const maxReason = 200

func (s *Service) toolRequestControl(ctx context.Context, _ *mcp.CallToolRequest, p *requestControlParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" || strings.TrimSpace(p.Reason) == "" {
		return nil, nil, fmt.Errorf("session_id and reason are required")
	}
	reason := strings.TrimSpace(p.Reason)
	if utf8.RuneCountInString(reason) > maxReason {
		return nil, nil, fmt.Errorf("reason is longer than %d characters", maxReason)
	}
	sess, err := s.ownedRunningSession(ctx, p.SessionID)
	if err != nil {
		return nil, nil, err
	}
	sid := sess.ID.String()
	a, ok := s.guest(ctx, sid)
	if !ok || a.Act {
		return textResult("you already may act in this session")
	}
	if err := s.deps.API.AskForControl(ctx, sid, reason); err != nil {
		return nil, nil, err
	}
	return s.waitForPerson(ctx, sid, defaultHumanWait)
}
