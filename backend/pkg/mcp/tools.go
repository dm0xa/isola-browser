package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog/log"

	"github.com/dm0xa/isola-browser/backend/pkg/api"
	"github.com/dm0xa/isola-browser/backend/pkg/config"
	"github.com/dm0xa/isola-browser/backend/pkg/graphopts"
	"github.com/dm0xa/isola-browser/backend/pkg/models"
	"github.com/dm0xa/isola-browser/backend/pkg/netfilter"
)

type Service struct {
	deps Deps

	// Resource-graph limits, overridable in tests. Zero means the package
	// defaults.
	graphTimeout  time.Duration
	graphMaxBytes int64

	// networkMaxBytes caps the /network payload get_network reads, overridable in
	// tests. Zero means maxGraphBytes.
	networkMaxBytes int64

	// navigateAttempt bounds one POST /navigate attempt, overridable in tests.
	// Zero means defaultNavigateAttemptTimeout.
	navigateAttempt time.Duration
}

// graphLimits resolves the resource-graph deadline and payload cap.
func (s *Service) graphLimits() (time.Duration, int64) {
	timeout, maxBytes := s.graphTimeout, s.graphMaxBytes
	if timeout <= 0 {
		timeout = graphRenderTimeout
	}
	if maxBytes <= 0 {
		maxBytes = maxGraphBytes
	}
	return timeout, maxBytes
}

// networkLimit resolves the /network payload cap.
func (s *Service) networkLimit() int64 {
	if s.networkMaxBytes > 0 {
		return s.networkMaxBytes
	}
	return maxGraphBytes
}

// byteLimitLabel renders a byte limit for an error message.
func byteLimitLabel(n int64) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d bytes", n)
}

func textResult(s string) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: s}},
	}, nil, nil
}

func parseUUID(s string) (uuid.UUID, error) {
	return uuid.Parse(strings.TrimSpace(s))
}

type sessionIDParams struct {
	SessionID string `json:"session_id" jsonschema:"Isola session UUID"`
}

type createSessionParams struct {
	URL          string   `json:"url" jsonschema:"URL to open in the isolated browser"`
	Tor          bool     `json:"tor,omitempty" jsonschema:"Route the session through Tor (SOCKS5). The browser gets no unproxied egress; the first load waits for a live circuit. Default false."`
	TorCountry   string   `json:"tor_country,omitempty" jsonschema:"Optional Tor exit country or countries to pin to, as ISO 3166-1 alpha-2 codes (e.g. 'se' or 'se,no'). Requires tor=true. Omit to use the server default, or any exit."`
	Mode         string   `json:"mode,omitempty" jsonschema:"Omit it to get hostile, the default, which is right for reading, searching and testing any site; broken certificates are accepted so the page still loads. Set restricted only when the person asks for it, or when the task needs a person to sign in or pay, a named secret or allowed_sites; pages with an untrusted certificate do not load there"`
	AllowedSites []string `json:"allowed_sites,omitempty" jsonschema:"Requires mode=restricted. Host names the session may open, subdomains included, e.g. ['example.com']. Links, redirects and popups to other sites are blocked. Omit for no limit"`
	WaitReady    *bool    `json:"wait_ready,omitempty" jsonschema:"Wait for CDP/snapshot readiness before returning (default true)"`
	WaitDocument *bool    `json:"wait_document,omitempty" jsonschema:"After CDP is ready, wait for a main-document network entry (default true)"`
}

// toRequest maps the MCP arguments onto the API's create-session request.
func (p *createSessionParams) toRequest() models.CreateSessionRequest {
	return models.CreateSessionRequest{
		URL:            strings.TrimSpace(p.URL),
		TorEnabled:     p.Tor,
		TorCountry:     strings.TrimSpace(p.TorCountry),
		Mode:           p.Mode,
		AllowedSites:   p.AllowedSites,
		NetworkMonitor: true,
	}
}

type navigateParams struct {
	SessionID    string `json:"session_id"`
	URL          string `json:"url"`
	WaitDocument *bool  `json:"wait_document,omitempty" jsonschema:"Wait for a Document network entry after navigation (default true)"`
}

type getNetworkParams struct {
	SessionID    string `json:"session_id"`
	Type         string `json:"type,omitempty" jsonschema:"Filter by resource type, e.g. Document or Script"`
	HostContains string `json:"host_contains,omitempty" jsonschema:"Only entries whose hostname contains this substring (a path or query does not match here; use url_contains)"`
	URLContains  string `json:"url_contains,omitempty" jsonschema:"Only entries whose full URL contains this substring"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Max entries to return after filtering"`
}

type getLinksParams struct {
	SessionID    string `json:"session_id"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Max links to return (default 200, max 1000)"`
	HostContains string `json:"host_contains,omitempty" jsonschema:"Only return links whose URL contains this substring"`
}

type clickParams struct {
	SessionID string `json:"session_id"`
	Ref       string `json:"ref,omitempty" jsonschema:"Element ref from a snapshot"`
	X         *int   `json:"x,omitempty" jsonschema:"With y and no ref: a point in the page area, in pixels as on your last screenshot without full_page. For maps and canvases, which have no refs"`
	Y         *int   `json:"y,omitempty"`
}

// dialogParams is how an action answers the confirm or prompt it raises. By
// default a session says no.
type dialogParams struct {
	AcceptDialog bool    `json:"accept_dialog,omitempty" jsonschema:"Answer OK to a confirm() or prompt() this action raises; without it the answer is Cancel. Only for something the person asked you to do; hand deleting, paying or sending to them with request_human"`
	PromptText   *string `json:"prompt_text,omitempty" jsonschema:"With accept_dialog: the text to give a prompt(). Omit to give its default"`
}

func (d dialogParams) addTo(body map[string]any) {
	if !d.AcceptDialog {
		return
	}
	body["accept_dialog"] = true
	if d.PromptText != nil {
		body["prompt_text"] = *d.PromptText
	}
}

// pressClickParams are click's own: hover presses nothing, so it raises no dialog.
type pressClickParams struct {
	clickParams
	dialogParams
}

type typeParams struct {
	SessionID string `json:"session_id"`
	Text      string `json:"text"`
	Ref       string `json:"ref,omitempty" jsonschema:"Element ref to type into; its current content is replaced. Omit to insert at the cursor of the focused field"`
	Append    bool   `json:"append,omitempty" jsonschema:"With ref: add to the end of the field instead of replacing its content"`
}

type screenshotParams struct {
	SessionID string `json:"session_id"`
	Format    string `json:"format,omitempty" jsonschema:"png or jpeg (default png, or jpeg with full_page)"`
	Quality   int    `json:"quality,omitempty" jsonschema:"JPEG quality 1-100 (default 85)"`
	FullPage  bool   `json:"full_page,omitempty" jsonschema:"Capture the whole page instead of the visible part, as up to 5 images from top to bottom"`
	Offset    int    `json:"offset,omitempty" jsonschema:"With full_page: start at this many pixels from the top of the page, to get the next part of a long page"`
	FullSize  bool   `json:"full_size,omitempty" jsonschema:"Keep a wide page at its real size instead of shrinking the picture to 1280 pixels wide. Costs more tokens; use it only when small text is unreadable"`
}

// screenshotMaxWidth is the width that pictures for an agent are shrunk to: text
// stays readable, and a 1920x1080 page costs less than half the tokens.
const screenshotMaxWidth = "1280"

type resourceGraphParams struct {
	SessionID  string `json:"session_id" jsonschema:"Isola session UUID"`
	Theme      string `json:"theme,omitempty" jsonschema:"Image theme: dark (default) or light"`
	Direction  string `json:"direction,omitempty" jsonschema:"Flow direction: horizontal (default) or vertical"`
	Expand     string `json:"expand,omitempty" jsonschema:"origin (default: the opened host's type groups), all (every group and resource), or collapsed (hosts only)"`
	Types      string `json:"types,omitempty" jsonschema:"Comma-separated resource types to keep: document,script,stylesheet,image,font,xhr,media,other"`
	FailedOnly bool   `json:"failed_only,omitempty" jsonschema:"Only draw failed requests"`
	Scale      int    `json:"scale,omitempty" jsonschema:"Raster scale 1-4 (default 2)"`
}

// newCreateSessionRequest builds the in-process request toolCreateSession hands
// to the API handler. The internal-caller marker keeps the REST api.token gate
// from rejecting a caller that already authenticated on /mcp (see
// docs/automation.md: MCP create_session is not gated by ISOLA_API_TOKEN).
func newCreateSessionRequest(ctx context.Context, body []byte) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/sessions", bytes.NewReader(body))
	// Keep the caller's address so the API handler's rate-limit guard sees the
	// real client instead of httptest's placeholder.
	if addr := clientAddrFromContext(ctx); addr != "" {
		req.RemoteAddr = addr
	}
	return req.WithContext(api.WithInternalSessionCreate(ctx))
}

func (s *Service) toolCreateSession(ctx context.Context, _ *mcp.CallToolRequest, p *createSessionParams) (*mcp.CallToolResult, any, error) {
	if p == nil || strings.TrimSpace(p.URL) == "" {
		return nil, nil, fmt.Errorf("url is required")
	}
	body, _ := json.Marshal(p.toRequest())
	req := newCreateSessionRequest(ctx, body)
	w := httptest.NewRecorder()
	s.deps.API.CreateSession(w, req)
	if w.Code != http.StatusAccepted {
		return nil, nil, fmt.Errorf("create session failed (%d): %s", w.Code, strings.TrimSpace(w.Body.String()))
	}
	var resp models.CreateSessionResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		return nil, nil, err
	}
	if err := s.claimSession(ctx, resp.ID); err != nil {
		s.abandonSession(ctx, resp.ID)
		return nil, nil, err
	}

	created := false
	defer func() {
		if created {
			return
		}
		s.abandonSession(ctx, resp.ID)
	}()

	if err := s.waitSessionRunning(ctx, resp.ID); err != nil {
		return nil, nil, err
	}
	waitReady := true
	if p.WaitReady != nil {
		waitReady = *p.WaitReady
	}
	automationReady := false
	documentSeen, loadError := false, ""
	if waitReady {
		if err := s.waitAutomationReady(ctx, resp.ID); err != nil {
			return nil, nil, err
		}
		automationReady = true
		waitDoc := true
		if p.WaitDocument != nil {
			waitDoc = *p.WaitDocument
		}
		if waitDoc {
			documentSeen, loadError = s.waitForDocumentNetwork(ctx, resp.ID, nil, 0, 25*time.Second)
		}
	}
	result := map[string]any{
		"session_id":       resp.ID,
		"url":              strings.TrimSpace(p.URL),
		"tor_enabled":      p.Tor,
		"automation_ready": automationReady,
		"document_seen":    documentSeen,
	}
	if loadError != "" {
		result["load_error"] = loadError
	}
	if left, err := s.sessionTime(ctx, resp.ID); err == nil {
		result["time"] = left
	}
	if p.Mode == config.ModeRestricted {
		result["mode"] = p.Mode
		result["allowed_sites"] = p.AllowedSites
		if secrets := s.usableSecrets(p.Mode, p.AllowedSites); secrets != nil {
			result["secrets"] = secrets
		}
	}
	if p.Tor {
		// Report the effective pin (server default applied) rather than only what
		// was passed, so an agent can confirm what the session actually uses.
		torCountry := p.TorCountry
		if id, perr := parseUUID(resp.ID); perr == nil {
			if sess, gerr := s.deps.Store.GetSession(ctx, id); gerr == nil && sess != nil {
				torCountry = sess.TorCountry
			}
		}
		result["tor_country"] = torCountry
	}
	if automationReady {
		if inspect, err := s.inspectSummary(ctx, resp.ID, false); err == nil {
			result["inspect"] = inspect
		}
	}
	out, _ := json.Marshal(result)
	created = true
	return textResult(string(out))
}

func (s *Service) toolNavigate(ctx context.Context, _ *mcp.CallToolRequest, p *navigateParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" || p.URL == "" {
		return nil, nil, fmt.Errorf("session_id and url are required")
	}
	if err := s.ensureSession(ctx, p.SessionID); err != nil {
		return nil, nil, err
	}
	target, err := s.checkSessionURL(ctx, p.SessionID, p.URL)
	if err != nil {
		return nil, nil, err
	}
	p.URL = target
	// Snapshot before navigating: a Document from an earlier page must not be
	// mistaken for this navigation's result (a failed load whose entry has
	// status 0 would otherwise report document_seen=true from history).
	seen := s.snapshotNetworkKeys(ctx, p.SessionID)
	_, failures := s.loadFailure(ctx, p.SessionID)
	if err := s.navigateStreamer(ctx, p.SessionID, p.URL); err != nil {
		return nil, nil, err
	}
	waitDoc := true
	if p.WaitDocument != nil {
		waitDoc = *p.WaitDocument
	}
	result := map[string]any{"status": "ok", "url": strings.TrimSpace(p.URL)}
	if waitDoc {
		documentSeen, loadError := s.waitForDocumentNetwork(ctx, p.SessionID, seen, failures, 25*time.Second)
		result["document_seen"] = documentSeen
		if loadError != "" {
			result["status"], result["load_error"] = "failed", loadError
		}
		if inspect, err := s.inspectSummary(ctx, p.SessionID, false); err == nil {
			result["inspect"] = inspect
		}
	}
	out, _ := json.Marshal(result)
	return textResult(string(out))
}

func (s *Service) toolClick(ctx context.Context, _ *mcp.CallToolRequest, p *pressClickParams) (*mcp.CallToolResult, any, error) {
	if p == nil {
		return s.pointerAction(ctx, nil, dialogParams{}, "/click", "clicked ")
	}
	return s.pointerAction(ctx, &p.clickParams, p.dialogParams, "/click", "clicked ")
}

func (s *Service) toolHover(ctx context.Context, _ *mcp.CallToolRequest, p *clickParams) (*mcp.CallToolResult, any, error) {
	return s.pointerAction(ctx, p, dialogParams{}, "/hover", "hovering ")
}

func (s *Service) pointerAction(ctx context.Context, p *clickParams, dialog dialogParams, path, done string) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" || (p.Ref == "" && (p.X == nil || p.Y == nil)) {
		return nil, nil, fmt.Errorf("session_id and ref (or x and y) are required")
	}
	if err := s.ensureSession(ctx, p.SessionID); err != nil {
		return nil, nil, err
	}
	payload, target := map[string]any{"ref": p.Ref}, p.Ref
	if p.Ref == "" {
		payload, target = map[string]any{"x": *p.X, "y": *p.Y}, fmt.Sprintf("%d,%d", *p.X, *p.Y)
	}
	dialog.addTo(payload)
	body, _, err := s.streamerPOST(ctx, p.SessionID, path, payload)
	if err != nil {
		return nil, nil, refError(err, p.Ref)
	}
	return s.actionResult(ctx, p.SessionID, done+target+parseEffect(body).String())
}

func (s *Service) toolType(ctx context.Context, _ *mcp.CallToolRequest, p *typeParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" || p.Text == "" {
		return nil, nil, fmt.Errorf("session_id and text are required")
	}
	sess, err := s.runningSession(ctx, p.SessionID)
	if err != nil {
		return nil, nil, err
	}
	if sec, err := s.secretFor(p.Text); err != nil {
		return nil, nil, err
	} else if sec != nil {
		if err := s.fillSecret(ctx, sess, p.Ref, sec); err != nil {
			return nil, nil, refError(err, p.Ref)
		}
		return textResult("filled {{" + sec.Name + "}}; use press_key Enter to submit")
	}
	payload := map[string]any{"text": p.Text}
	if p.Ref != "" {
		payload["ref"] = p.Ref
		payload["append"] = p.Append
	}
	body, _, err := s.streamerPOST(ctx, p.SessionID, "/type", payload)
	if err != nil {
		return nil, nil, refError(err, p.Ref)
	}
	return textResult("typed" + describeField(typedBody(body)) + "; use press_key Enter to submit")
}

type typedField struct {
	Value  string `json:"value"`
	Hidden bool   `json:"hidden"`
	Length int    `json:"length"`
}

func typedBody(body []byte) *typedField {
	var res struct {
		Field *typedField `json:"field"`
	}
	_ = json.Unmarshal(body, &res)
	return res.Field
}

// describeField says what the field holds after typing, so a rejected or
// reformatted value is visible without another snapshot. Empty when the
// streamer could not read the field.
func describeField(f *typedField) string {
	if f == nil {
		return ""
	}
	if f.Hidden {
		return fmt.Sprintf("; the password field now holds %d characters", f.Length)
	}
	return fmt.Sprintf("; the field now holds %q (%d characters)", f.Value, f.Length)
}

func (s *Service) toolInspectSession(ctx context.Context, _ *mcp.CallToolRequest, p *sessionIDParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" {
		return nil, nil, fmt.Errorf("session_id is required")
	}
	if err := s.ensureSession(ctx, p.SessionID); err != nil {
		return nil, nil, err
	}
	out, err := s.inspectSummary(ctx, p.SessionID, true)
	if err != nil {
		return nil, nil, err
	}
	b, _ := json.Marshal(out)
	return textResult(string(b))
}

func buildInspectSummary(snapBody, netBody []byte) map[string]any {
	summary := map[string]any{
		"page_title": "",
		"nodes":      0,
		"network": map[string]any{
			"entry_count": 0,
			"documents":   []map[string]any{},
		},
	}
	var snap struct {
		Nodes []struct {
			Role string `json:"role"`
			Name string `json:"name"`
		} `json:"nodes"`
		Total *int `json:"total"`
	}
	if json.Unmarshal(snapBody, &snap) == nil {
		summary["nodes"] = len(snap.Nodes)
		if snap.Total != nil {
			summary["nodes"] = *snap.Total
		}
		for _, n := range snap.Nodes {
			if n.Role == "RootWebArea" && n.Name != "" {
				summary["page_title"] = n.Name
				break
			}
		}
	}
	var net struct {
		Entries []struct {
			URL    string `json:"url"`
			Status int    `json:"status"`
			Type   string `json:"type"`
			Method string `json:"method"`
		} `json:"entries"`
	}
	if json.Unmarshal(netBody, &net) == nil {
		summary["network"] = map[string]any{"entry_count": len(net.Entries)}
		docs := make([]map[string]any, 0, 4)
		for _, e := range net.Entries {
			if e.Type != "Document" {
				continue
			}
			docs = append(docs, map[string]any{
				"url": e.URL, "status": e.Status, "method": e.Method,
			})
			if len(docs) >= 5 {
				break
			}
		}
		summary["network"] = map[string]any{
			"entry_count": len(net.Entries),
			"documents":   docs,
		}
	}
	return summary
}

// screenshotResponse is the streamer's /screenshot payload: the encoded image
// plus the dimensions a client without image support can quote.
type screenshotResponse struct {
	Format     string `json:"format"`
	MIME       string `json:"mime"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	DataBase64 string `json:"data_base64"`
}

func (s *Service) toolScreenshot(ctx context.Context, _ *mcp.CallToolRequest, p *screenshotParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" {
		return nil, nil, fmt.Errorf("session_id is required")
	}
	if err := s.ensureSession(ctx, p.SessionID); err != nil {
		return nil, nil, err
	}
	if p.FullPage {
		return s.fullPageScreenshot(ctx, p)
	}
	if p.Offset != 0 {
		return nil, nil, fmt.Errorf("offset needs full_page=true")
	}
	q := url.Values{}
	format := strings.ToLower(strings.TrimSpace(p.Format))
	if format != "" {
		q.Set("format", format)
	}
	if p.Quality > 0 {
		q.Set("quality", fmt.Sprintf("%d", p.Quality))
	}
	if !p.FullSize {
		q.Set("max_width", screenshotMaxWidth)
	}
	path := "/screenshot"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	body, _, err := s.streamerGET(ctx, p.SessionID, path)
	if err != nil {
		return nil, nil, err
	}

	var shot screenshotResponse
	if err := json.Unmarshal(body, &shot); err != nil {
		return nil, nil, fmt.Errorf("screenshot: unexpected streamer payload: %w", err)
	}
	if shot.DataBase64 == "" {
		return nil, nil, fmt.Errorf("screenshot: streamer returned no image data")
	}
	data, err := base64.StdEncoding.DecodeString(shot.DataBase64)
	if err != nil {
		return nil, nil, fmt.Errorf("screenshot: decode image: %w", err)
	}
	mime := strings.TrimSpace(shot.MIME)
	if mime == "" {
		mime = "image/png"
		if strings.EqualFold(strings.TrimSpace(shot.Format), "jpeg") {
			mime = "image/jpeg"
		}
	}
	fmtName := strings.TrimSpace(shot.Format)
	if fmtName == "" {
		fmtName = "png"
	}

	// Same two-block shape as resource_graph: the image travels as an image
	// block a client can render, and the text block carries the metadata a
	// client without image support can quote. base64 is not duplicated into the
	// text block.
	meta, err := json.Marshal(map[string]any{
		"format": fmtName,
		"mime":   mime,
		"width":  shot.Width,
		"height": shot.Height,
		"bytes":  len(data),
	})
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: string(meta)},
			&mcp.ImageContent{Data: data, MIMEType: mime},
		},
	}, nil, nil
}

const (
	// graphRenderTimeout matches the REST proxy budget (pkg/api): the streamer
	// does the same work whichever path asks for it.
	graphRenderTimeout = 45 * time.Second
	// maxGraphBytes caps the PNG embedded in one JSON-RPC response. The SDK
	// base64-encodes it, so 8 MiB becomes ~10.7 MiB on the wire and is held by
	// both the control plane and the agent.
	maxGraphBytes = 8 << 20
)

func (s *Service) toolResourceGraph(ctx context.Context, _ *mcp.CallToolRequest, p *resourceGraphParams) (*mcp.CallToolResult, any, error) {
	if p == nil || strings.TrimSpace(p.SessionID) == "" {
		return nil, nil, fmt.Errorf("session_id is required")
	}
	if err := s.ensureSession(ctx, p.SessionID); err != nil {
		return nil, nil, err
	}

	scale := p.Scale
	if scale == 0 {
		scale = graphopts.DefaultScale
	}
	if scale < graphopts.MinScale || scale > graphopts.MaxScale {
		return nil, nil, fmt.Errorf("scale must be %d-%d", graphopts.MinScale, graphopts.MaxScale)
	}

	q := url.Values{}
	set := func(key, value string) {
		if v := strings.TrimSpace(value); v != "" {
			q.Set(key, v)
		}
	}
	set("theme", p.Theme)
	set("direction", p.Direction)
	set("expand", p.Expand)
	set("type", p.Types)
	if p.FailedOnly {
		q.Set("failed", "1")
	}
	q.Set("scale", strconv.Itoa(scale))

	opts, err := graphopts.Parse(q)
	if err != nil {
		return nil, nil, err
	}
	graphPath := "/graph.png?" + opts.Query().Encode()

	timeout, maxBytes := s.graphLimits()
	body, _, err := s.streamerGETLimited(ctx, p.SessionID, graphPath, timeout, maxBytes)
	if err != nil {
		if errors.Is(err, ErrResponseTooLarge) {
			return nil, nil, fmt.Errorf("resource graph exceeds the %s limit; retry with scale=1 or expand=collapsed", byteLimitLabel(maxBytes))
		}
		return nil, nil, err
	}

	// The PNG travels as an image block so a client can render it; the text
	// block carries the metadata a client without image support can quote.
	meta := map[string]any{
		"format": "png",
		"bytes":  len(body),
		"theme":  opts.Theme,
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(body)); err == nil {
		meta["width"] = cfg.Width
		meta["height"] = cfg.Height
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: string(metaJSON)},
			&mcp.ImageContent{Data: body, MIMEType: "image/png"},
		},
	}, nil, nil
}

func (s *Service) toolGetNetwork(ctx context.Context, _ *mcp.CallToolRequest, p *getNetworkParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" {
		return nil, nil, fmt.Errorf("session_id is required")
	}
	if err := s.ensureSession(ctx, p.SessionID); err != nil {
		return nil, nil, err
	}
	maxBytes := s.networkLimit()
	body, _, err := s.streamerGETLimited(ctx, p.SessionID, "/network", defaultStreamerTimeout, maxBytes)
	if err != nil {
		if errors.Is(err, ErrResponseTooLarge) {
			return nil, nil, fmt.Errorf("network log exceeds the %s limit; retry with limit=200, or add a type/host_contains/url_contains filter", byteLimitLabel(maxBytes))
		}
		return nil, nil, err
	}
	if p.Type == "" && p.HostContains == "" && p.URLContains == "" && p.Limit <= 0 {
		return textResult(string(body))
	}

	typ := strings.TrimSpace(p.Type)
	hostNeedle := netfilter.Needle(p.HostContains)
	urlNeedle := netfilter.Needle(p.URLContains)
	out, err := netfilter.FilterEntriesRaw(body, p.Limit, func(meta netfilter.EntryMeta) bool {
		if typ != "" && !strings.EqualFold(meta.Type, typ) {
			return false
		}
		return netfilter.MatchesHost(meta, hostNeedle) && netfilter.MatchesURL(meta, urlNeedle)
	})
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(out))
}

func (s *Service) toolGetLinks(ctx context.Context, _ *mcp.CallToolRequest, p *getLinksParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" {
		return nil, nil, fmt.Errorf("session_id is required")
	}
	if err := s.ensureSession(ctx, p.SessionID); err != nil {
		return nil, nil, err
	}
	q := url.Values{}
	if p.Limit > 0 {
		q.Set("limit", fmt.Sprintf("%d", p.Limit))
	}
	if hc := strings.TrimSpace(p.HostContains); hc != "" {
		q.Set("host_contains", hc)
	}
	path := "/links"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	body, code, err := s.streamerGET(ctx, p.SessionID, path)
	if err != nil {
		if code == http.StatusNotFound {
			return nil, nil, fmt.Errorf("get_links is not supported by this streamer image (update the browser node)")
		}
		return nil, nil, err
	}
	return textResult(string(body))
}

func (s *Service) toolCloseSession(ctx context.Context, _ *mcp.CallToolRequest, p *sessionIDParams) (*mcp.CallToolResult, any, error) {
	if p == nil || p.SessionID == "" {
		return nil, nil, fmt.Errorf("session_id is required")
	}
	// Owned, not necessarily running: an agent may close a session that failed.
	id, err := parseUUID(p.SessionID)
	if err != nil || !s.ownsSession(ctx, id.String()) {
		return nil, nil, fmt.Errorf("session not found")
	}
	if _, invited := s.guest(ctx, id.String()); invited {
		return nil, nil, errNotYours
	}
	if err := s.terminateSession(ctx, p.SessionID); err != nil {
		return nil, nil, err
	}
	return textResult("terminated")
}

// abandonSession tears down a session the caller never received an id for — so
// nothing else can close it. It detaches from the caller's context, which may be
// exactly what failed, and never masks the original error.
func (s *Service) abandonSession(ctx context.Context, sessionID string) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := s.terminateSession(cleanupCtx, sessionID); err != nil {
		log.Error().Err(err).Str("session_id", sessionID).Msg("mcp: abandoned, not terminated")
	}
}

// terminateSession deletes a session through the API handler so the owner's
// DELETE and the MCP path run the same finalize (container stop, cache cleanup,
// hooks).
func (s *Service) terminateSession(ctx context.Context, sessionID string) error {
	token, err := s.deps.Cache.Get(ctx, controlTokenKey(sessionID))
	if err != nil || token == "" {
		return fmt.Errorf("session control token not found")
	}
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", sessionID)
	req := httptest.NewRequest(http.MethodDelete, "/api/sessions/"+sessionID, nil)
	req.Header.Set("X-Session-Token", token)
	req = req.WithContext(context.WithValue(ctx, chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()
	s.deps.API.DeleteSession(w, req)
	if w.Code != http.StatusOK {
		return fmt.Errorf("close session failed (%d): %s", w.Code, strings.TrimSpace(w.Body.String()))
	}
	return nil
}

func (s *Service) ensureSession(ctx context.Context, sessionID string) error {
	_, err := s.runningSession(ctx, sessionID)
	return err
}

// runningSession resolves a session id and requires it to be running; callers
// that need its fields (the target URL, for cookie defaults) use this instead
// of fetching twice. It fails while a person has the browser.
func (s *Service) runningSession(ctx context.Context, sessionID string) (*models.Session, error) {
	sess, err := s.ownedRunningSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return sess, s.checkNotHandedOver(ctx, sess.ID.String())
}

func (s *Service) ownedRunningSession(ctx context.Context, sessionID string) (*models.Session, error) {
	id, err := parseUUID(sessionID)
	if err != nil {
		return nil, fmt.Errorf("invalid session_id")
	}
	sess, err := s.deps.Store.GetSession(ctx, id)
	if err != nil || sess == nil {
		return nil, fmt.Errorf("session not found")
	}
	// Same answer as a missing session: never reveal that someone else's exists.
	if !s.ownsSession(ctx, id.String()) {
		if a, ok := s.guest(ctx, id.String()); ok && a.Removed {
			return nil, errRemoved
		}
		return nil, fmt.Errorf("session not found")
	}
	if sess.Status != models.SessionStatusRunning {
		return nil, fmt.Errorf("session is not running (status=%s)", sess.Status)
	}
	// A tool call is activity: an agent works without a viewer attached, and the
	// idle reaper must not end the session under it.
	_ = s.deps.Store.UpdateLastActivity(ctx, id)
	if err := s.checkGuest(ctx, id.String()); err != nil {
		return nil, err
	}
	return sess, nil
}

// Annotation sets. Clients use them to skip confirmation for reads and to
// ask before destructive calls.
var (
	falseHint   = false
	trueHint    = true
	readOnly    = &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &falseHint}
	openRead    = &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &trueHint}
	action      = &mcp.ToolAnnotations{DestructiveHint: &falseHint, OpenWorldHint: &falseHint}
	openAction  = &mcp.ToolAnnotations{DestructiveHint: &falseHint, OpenWorldHint: &trueHint}
	destructive = &mcp.ToolAnnotations{DestructiveHint: &trueHint, IdempotentHint: true, OpenWorldHint: &falseHint}
)

func registerTools(server *mcp.Server, svc *Service) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "create_session",
		Description: "Start an isolated browser session at url and wait until it can be driven. tor=true routes all traffic through Tor (tor_country pins the exit, e.g. 'se'). Returns session_id; next call snapshot.",
		Annotations: openAction,
	}, svc.toolCreateSession)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "navigate",
		Description: "Load a URL in the active tab and wait for the document. Answers with the page url and title.",
		Annotations: openAction,
	}, svc.toolNavigate)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "set_session_data",
		Description: "Push cookies (domain defaults to the session target), extra request headers for the active tab, and localStorage/sessionStorage on the current origin. reload=true applies them to the current page in one call.",
		Annotations: action,
	}, svc.toolSetSessionData)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "inspect_session",
		Description: "Cheap page summary: title, element count and recent document requests. Use it to check where a session is without a full snapshot.",
		Annotations: readOnly,
	}, svc.toolInspectSession)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "snapshot",
		Description: "The page's elements as compact lines 'e12 link \"Docs\"'. Use the refs with click, type, press_key and scroll; a ref stays valid while its element is on the page. Long pages end with the offset of the next part; narrow them with interactive_only=true and/or contains='text'.",
		Annotations: readOnly,
	}, svc.toolSnapshot)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "screenshot",
		Description: "PNG or JPEG of the active tab. Costly in tokens: prefer snapshot or read_page unless the visual layout matters. full_page=true captures the page from top to bottom without scrolling it yourself, in up to 5 images; a longer page ends with the offset of the next part.",
		Annotations: readOnly,
	}, svc.toolScreenshot)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "click",
		Description: "Scroll an element into view and click it, by ref from a snapshot, or click a point (x, y) on a map or canvas. Fails, without clicking, when something covers the element. Answers with the page url and title and what changed: new tabs, alerts, blocked addresses, or nothing.",
		Annotations: action,
	}, svc.toolClick)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "hover",
		Description: "Move the pointer over an element (ref) or point (x, y) without clicking, for menus and tooltips that open on hover. Answers like click.",
		Annotations: action,
	}, svc.toolHover)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "fill_form",
		Description: "Set several form fields in one call: text, selects (option label), checkboxes and radio buttons (true/false), dates (YYYY-MM-DD). Answers with what each field holds, or why it could not be set. Does not submit.",
		Annotations: action,
	}, svc.toolFillForm)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "read_page",
		Description: "The page's visible text with headings, lists and tables, main content only unless whole_page=true. Best way to read an article. find='phrase' returns the passages around it. Long pages end with the offset of the next part.",
		Annotations: readOnly,
	}, svc.toolReadPage)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "request_human",
		Description: "Ask a person to do one step in this browser, then call wait_for_human. kind=check is for a captcha or another 'are you human' test and works in every session. Signing in, paying or approving something needs a session with mode=restricted and allowed_sites. Returns a link to give them, unless they already have the page open.",
		Annotations: openAction,
	}, svc.toolRequestHuman)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "wait_for_human",
		Description: "Wait for the person: until they finish a request_human step, answer request_control, or let you continue after a pause. Says whether they have opened the link. Call again while it answers 'still waiting'.",
		Annotations: readOnly,
	}, svc.toolWaitForHuman)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "session_time",
		Description: "Minutes left before the session closes by itself. extend=true adds time, up to the server's maximum.",
		Annotations: action,
	}, svc.toolSessionTime)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "type",
		Description: "Type text into ref, replacing what the field holds (append=true adds to it), or at the cursor when ref is omitted. Answers with the field's new value. Does not submit: follow with press_key Enter.",
		Annotations: action,
	}, svc.toolType)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "press_key",
		Description: "Press a key or chord: Enter, Tab, Escape, Backspace, ArrowDown, PageDown, ctrl+a, shift+Tab. Optional ref is clicked first. Use Enter to submit forms and search boxes.",
		Annotations: action,
	}, svc.toolPressKey)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "scroll",
		Description: "Scroll the page (or the element ref) by direction and amount (default one screen down). Take a snapshot afterwards to see new content.",
		Annotations: action,
	}, svc.toolScroll)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "wait_for",
		Description: "Wait until text appears, text_gone disappears, and/or the network is idle for network_idle_ms. Use after actions that load content instead of retrying snapshot.",
		Annotations: readOnly,
	}, svc.toolWaitFor)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "history",
		Description: "Go back, forward or reload in the active tab. Answers with the new page url and title.",
		Annotations: action,
	}, svc.toolHistory)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "tabs",
		Description: "List the browser tabs (* = active), or open (new), switch to, or close one by id. Check after a click that may open a new tab.",
		Annotations: action,
	}, svc.toolTabs)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_network",
		Description: "Network log with headers, TLS, redirects, third-party and tracker flags. Filter with type, host_contains, url_contains and limit to keep the answer small.",
		Annotations: readOnly,
	}, svc.toolGetNetwork)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_headers",
		Description: "Response headers (and TLS summary) per request, documents only by default. Filters: host_contains, url_contains, type, limit, include_tls. Use get_posture for the security verdict.",
		Annotations: readOnly,
	}, svc.toolGetHeaders)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_posture",
		Description: "Security-header audit per document (HSTS, CSP, frame protection, nosniff, Referrer-Policy, Permissions-Policy, COOP/COEP) with a 0-7 score and A-F grade.",
		Annotations: readOnly,
	}, svc.toolGetPosture)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_redirects",
		Description: "Redirect chains with each hop's status code (documents only by default). Filters: host_contains, limit.",
		Annotations: readOnly,
	}, svc.toolGetRedirects)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_trackers",
		Description: "Third-party and tracker inventory: per-host requests and bytes, tracker families, beacons and cookie fingerprints. Filters: third_party_only, include_beacons, include_cookies, limit.",
		Annotations: readOnly,
	}, svc.toolGetTrackers)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "host_intel",
		Description: "Passive DNS intelligence for a host: IPs, PTR, ASN/org/country and CNAME chain. Omit host to use the current document host. Sends nothing to the target.",
		Annotations: readOnly,
	}, svc.toolHostIntel)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "probe_host",
		Description: "Active recon from the sandbox, one bounded request per check: robots, securitytxt, sitemap, wellknown, favicon. Default robots,securitytxt,sitemap. Contacts the target host.",
		Annotations: openRead,
	}, svc.toolProbeHost)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "resource_graph",
		Description: "The captured network drawn as a PNG (hosts -> resource types -> files). Options: theme, direction, expand, types, failed_only, scale.",
		Annotations: readOnly,
	}, svc.toolResourceGraph)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_links",
		Description: "Links on the active page (href + text) with the page url and title. Filters: limit, host_contains. Cheaper than a snapshot when you only need to navigate.",
		Annotations: readOnly,
	}, svc.toolGetLinks)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "attach_session",
		Description: "Join a session a person has open, with the invite code they gave you. Answers with the session_id, the page, and whether you may act or only look.",
		Annotations: action,
	}, svc.toolAttachSession)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "request_control",
		Description: "In a session you joined with look only: ask the person to let you click, type and open pages. They answer in their viewer.",
		Annotations: action,
	}, svc.toolRequestControl)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "close_session",
		Description: "End the session and destroy its browser container. Irreversible; call it when done.",
		Annotations: destructive,
	}, svc.toolCloseSession)
}
