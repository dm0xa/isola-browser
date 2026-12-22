package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/dm0xa/isola-browser/backend/pkg/config"
	"github.com/dm0xa/isola-browser/backend/pkg/models"
)

// --- read_page --------------------------------------------------------------

type readPageParams struct {
	SessionID string `json:"session_id"`
	Find      string `json:"find,omitempty" jsonschema:"Return only the passages around this text (case-insensitive)"`
	WholePage bool   `json:"whole_page,omitempty" jsonschema:"Include menus, sidebars and footers instead of the main content only"`
	Offset    int    `json:"offset,omitempty" jsonschema:"Start at this character, to read the next part of a long page"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Max characters (default 8000, max 40000)"`
}

func (p readPageParams) path() string {
	q := url.Values{}
	if p.WholePage {
		q.Set("whole", "1")
	}
	if f := strings.TrimSpace(p.Find); f != "" {
		q.Set("find", f)
	}
	if p.Offset > 0 {
		q.Set("offset", strconv.Itoa(p.Offset))
	}
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	return "/text?" + q.Encode()
}

func (s *Service) toolReadPage(ctx context.Context, _ *mcp.CallToolRequest, p *readPageParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" {
		return nil, nil, fmt.Errorf("session_id is required")
	}
	if p.Offset < 0 {
		return nil, nil, fmt.Errorf("offset must not be negative")
	}
	if err := s.ensureSession(ctx, p.SessionID); err != nil {
		return nil, nil, err
	}
	body, status, err := s.streamerGET(ctx, p.SessionID, p.path())
	if err != nil {
		return nil, nil, needsNewerImage(err, status, "read_page")
	}
	out, err := formatPageText(body, *p)
	if err != nil {
		return nil, nil, err
	}
	if strings.HasPrefix(out, "chrome-error:") {
		if why, _ := s.loadFailure(ctx, p.SessionID); why != "" {
			return textResult("the page did not load: " + why)
		}
	}
	return textResult(out)
}

// needsNewerImage explains a route the sandbox does not have.
func needsNewerImage(err error, status int, tool string) error {
	if status == http.StatusNotFound {
		return fmt.Errorf("%s needs a newer browser image than this session runs", tool)
	}
	return err
}

// formatPageText puts a line of facts first and last, and the page's own text
// between markers, so the page cannot pass its text off as the tool's.
func formatPageText(body []byte, p readPageParams) (string, error) {
	var page struct {
		URL        string `json:"url"`
		Title      string `json:"title"`
		Main       bool   `json:"main"`
		Text       string `json:"text"`
		Cut        bool   `json:"cut"`
		Offset     int    `json:"offset"`
		Total      int    `json:"total"`
		MatchCount int    `json:"match_count"`
		Matches    []struct {
			Offset int    `json:"offset"`
			Text   string `json:"text"`
		} `json:"matches"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return "", err
	}
	scope := "whole page"
	if page.Main {
		scope = "main content; whole_page=true adds the rest"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s %q, %d characters (%s)\n", page.URL, page.Title, page.Total, scope)

	if strings.TrimSpace(p.Find) != "" {
		fmt.Fprintf(&sb, "%d matches for %q\n", page.MatchCount, p.Find)
		for _, m := range page.Matches {
			fmt.Fprintf(&sb, "at %d: %q\n", m.Offset, m.Text)
		}
		if n := len(page.Matches); n > 0 {
			fmt.Fprintf(&sb, "read around a match with offset=%d\n", max(page.Matches[0].Offset-1000, 0))
		}
		return sb.String(), nil
	}

	fmt.Fprintf(&sb, "--- page text ---\n%s\n--- end of page text ---\n", strings.ReplaceAll(page.Text, "\n---", "\n ---"))
	if next := page.Offset + len([]rune(page.Text)); next < page.Total {
		fmt.Fprintf(&sb, "%d characters left; continue with offset=%d\n", page.Total-next, next)
	} else if page.Cut {
		sb.WriteString("the page is longer than can be read; this is where reading stopped\n")
	}
	return sb.String(), nil
}

// --- fill_form --------------------------------------------------------------

type fillField struct {
	Ref   string `json:"ref" jsonschema:"Element ref from a snapshot"`
	Value string `json:"value" jsonschema:"Text; an option's label for a select; true or false for a checkbox, switch or radio button; YYYY-MM-DD for a date. Empty clears a text field. {{name}} fills a named secret into a password field"`
}

type fillFormParams struct {
	SessionID string      `json:"session_id"`
	Fields    []fillField `json:"fields" jsonschema:"Fields to set, in order (max 50)"`
}

func (s *Service) toolFillForm(ctx context.Context, _ *mcp.CallToolRequest, p *fillFormParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" || len(p.Fields) == 0 || len(p.Fields) > 50 {
		return nil, nil, fmt.Errorf("session_id and 1 to 50 fields are required")
	}
	sess, err := s.runningSession(ctx, p.SessionID)
	if err != nil {
		return nil, nil, err
	}
	// Secrets go last and one by one, each with its own check of the site.
	var plain []fillField
	type secretField struct {
		ref string
		sec *config.NamedSecret
	}
	var secrets []secretField
	for _, f := range p.Fields {
		sec, err := s.secretFor(f.Value)
		if err != nil {
			return nil, nil, err
		}
		if sec == nil {
			plain = append(plain, f)
		} else {
			secrets = append(secrets, secretField{f.Ref, sec})
		}
	}
	out, failed := "", 0
	if len(plain) > 0 {
		body, status, err := s.streamerPOSTLimited(ctx, p.SessionID, "/fill", map[string]any{"fields": plain}, time.Minute)
		if err != nil {
			return nil, nil, needsNewerImage(err, status, "fill_form")
		}
		if out, failed, err = formatFill(body); err != nil {
			return nil, nil, err
		}
	}
	for _, f := range secrets {
		line := fmt.Sprintf("%s filled with {{%s}}", f.ref, f.sec.Name)
		if err := s.fillSecret(ctx, sess, f.ref, f.sec); err != nil {
			failed++
			line = fmt.Sprintf("%s FAILED: %v", f.ref, refError(err, f.ref))
		}
		out = strings.TrimPrefix(out+"\n"+line, "\n")
	}
	if failed == len(p.Fields) {
		return nil, nil, fmt.Errorf("no field was set\n%s", out)
	}
	return textResult(out)
}

func formatFill(body []byte) (string, int, error) {
	var res struct {
		Results []struct {
			Ref   string      `json:"ref"`
			Error string      `json:"error"`
			Field *typedField `json:"field"`
		} `json:"results"`
		Report actionEffect `json:"report"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return "", 0, err
	}
	var sb strings.Builder
	failed := 0
	for _, r := range res.Results {
		if r.Error != "" {
			failed++
			fmt.Fprintf(&sb, "%s FAILED: %v\n", r.Ref, refError(fmt.Errorf("%s", r.Error), r.Ref))
			continue
		}
		fmt.Fprintf(&sb, "%s set%s\n", r.Ref, describeField(r.Field))
	}
	fmt.Fprintf(&sb, "%d of %d fields set", len(res.Results)-failed, len(res.Results))
	res.Report.Changed = nil // the lines above already say what was set
	sb.WriteString(res.Report.String())
	return sb.String(), failed, nil
}

// --- session_time -----------------------------------------------------------

type sessionTimeParams struct {
	SessionID string `json:"session_id"`
	Extend    bool   `json:"extend,omitempty" jsonschema:"Add time to the session"`
}

// timeLeft is a session's remaining life. Unlimited sessions have no end.
type timeLeft struct {
	Unlimited   bool `json:"unlimited,omitempty"`
	MinutesLeft int  `json:"minutes_left"`
	// CanExtend reports whether the server's maximum leaves room for more.
	CanExtend bool `json:"can_extend"`
	// MaxMinutesLeft is what extending as often as possible would give now.
	MaxMinutesLeft int `json:"max_minutes_left,omitempty"`
}

func (s *Service) sessionTime(ctx context.Context, sessionID string) (timeLeft, error) {
	id, err := parseUUID(sessionID)
	if err != nil {
		return timeLeft{}, fmt.Errorf("invalid session_id")
	}
	sess, err := s.deps.Store.GetSession(ctx, id)
	if err != nil || sess == nil {
		return timeLeft{}, fmt.Errorf("session not found")
	}
	maxMin := 0
	if s.deps.Cfg != nil {
		maxMin = s.deps.Cfg.SessionMaxMin
	}
	return timeLeftOf(sess, maxMin, time.Now()), nil
}

func timeLeftOf(sess *models.Session, maxMin int, now time.Time) timeLeft {
	if sess.ExpiresAt == nil {
		return timeLeft{Unlimited: true}
	}
	end := sess.CreatedAt.Add(time.Duration(maxMin) * time.Minute)
	return timeLeft{
		MinutesLeft:    max(int(sess.ExpiresAt.Sub(now).Minutes()), 0),
		CanExtend:      sess.ExpiresAt.Before(end),
		MaxMinutesLeft: max(int(end.Sub(now).Minutes()), 0),
	}
}

func (s *Service) toolSessionTime(ctx context.Context, _ *mcp.CallToolRequest, p *sessionTimeParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" {
		return nil, nil, fmt.Errorf("session_id is required")
	}
	sess, err := s.ownedRunningSession(ctx, p.SessionID)
	if err != nil {
		return nil, nil, err
	}
	left, err := s.sessionTime(ctx, sess.ID.String())
	if err != nil {
		return nil, nil, err
	}
	if _, invited := s.guest(ctx, sess.ID.String()); invited && p.Extend {
		return nil, nil, errNotYours
	}
	if p.Extend && !left.Unlimited {
		if !left.CanExtend {
			return nil, nil, fmt.Errorf("the session is at the server's maximum length; it closes in %d minutes. Finish, or create a new session", left.MinutesLeft)
		}
		if err := s.extendSession(ctx, sess.ID.String()); err != nil {
			return nil, nil, err
		}
		if left, err = s.sessionTime(ctx, sess.ID.String()); err != nil {
			return nil, nil, err
		}
	}
	out, _ := json.Marshal(left)
	return textResult(string(out))
}

// extendSession goes through the API handler, like terminateSession, so the
// maximum and the cache lifetimes are applied in one place.
func (s *Service) extendSession(ctx context.Context, sessionID string) error {
	token, err := s.deps.Cache.Get(ctx, controlTokenKey(sessionID))
	if err != nil || token == "" {
		return fmt.Errorf("session control token not found")
	}
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", sessionID)
	req := httptest.NewRequest(http.MethodPatch, "/api/sessions/"+sessionID, nil)
	req.Header.Set("X-Session-Token", token)
	req = req.WithContext(context.WithValue(ctx, chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()
	s.deps.API.ExtendSession(w, req)
	if w.Code != http.StatusOK {
		return fmt.Errorf("extend session failed (%d): %s", w.Code, strings.TrimSpace(w.Body.String()))
	}
	return nil
}
