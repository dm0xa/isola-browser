package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/dm0xa/isola-browser/backend/pkg/capture"
	"github.com/dm0xa/isola-browser/backend/pkg/config"
	"github.com/dm0xa/isola-browser/backend/pkg/graphopts"
	isomw "github.com/dm0xa/isola-browser/backend/pkg/middleware"
	"github.com/dm0xa/isola-browser/backend/pkg/models"
	"github.com/dm0xa/isola-browser/backend/pkg/orchestrator"
	"github.com/dm0xa/isola-browser/backend/pkg/store"
	"github.com/dm0xa/isola-browser/backend/pkg/version"
)

// Extension points — main.go populates these from the plugin registry; handler code is module-unaware.

// SessionEvent carries metadata for lifecycle callbacks.
type SessionEvent struct {
	SessionID   string
	UserID      string
	ContainerID string
	TargetURL   string
	BrowserType string
	VncPassword string
	Host        string
	Port        int
	CdpPort     int
}

// PluginConfigFunc returns plugin metadata for the /api/config endpoint.
type PluginConfigFunc func() []map[string]interface{}

// HandlerExt holds optional extension points plugged in by main.go.
// Every field is nil-safe — if nil the corresponding feature is simply disabled.
type HandlerExt struct {
	// ValidateSession is called before a session is provisioned. One shot — main.go
	// composes guards + URL policies into a single func. Non-nil error = reject.
	ValidateSession func(ctx context.Context, r *http.Request, userID uuid.UUID, fingerprint, targetURL string) error
	// OnSessionReady fires after container is running + DB updated.
	OnSessionReady func(ctx context.Context, ev SessionEvent)
	// OnSessionDeleted fires after a session is terminated + container removed.
	OnSessionDeleted func(ctx context.Context, ev SessionEvent)
	// PluginConfig provides frontend plugin metadata. Nil = no plugins.
	PluginConfig PluginConfigFunc
}

// Handler holds dependencies for HTTP handlers.
type Handler struct {
	// handoverMu keeps a person's answer from landing on a handover the agent is replacing.
	handoverMu sync.Mutex
	// agentMu guards the invite codes and the record of an invited agent.
	agentMu sync.Mutex

	store *store.MemStore
	cache *store.MemCache
	orch  *orchestrator.Orchestrator
	cfg   *config.Config
	ext   *HandlerExt
	warm  *orchestrator.WarmPool

	// Capture pulls resource archives out of a sandbox before it stops. Nil or
	// disabled when capture.enabled is false; the handlers answer
	// capture_disabled in that case.
	Capture *capture.Manager

	// warmPinWarnOnce logs the DNS-pin downgrade for warm claims once per
	// process instead of on every claim.
	warmPinWarnOnce sync.Once

	// Resource-graph proxy limits. Fields rather than consts so tests can
	// shrink them; New installs the production defaults.
	graphRenderTimeout time.Duration
	maxGraphBytes      int64
	maxGraphInFlight   int

	// graphInFlight counts in-flight renders per session so one caller cannot
	// run several renders at once inside a memory-capped sandbox.
	graphMu         sync.Mutex
	graphInFlightBy map[uuid.UUID]int
}

// New creates a new Handler.
func New(store *store.MemStore, cache *store.MemCache, orch *orchestrator.Orchestrator, cfg *config.Config) *Handler {
	return &Handler{
		store: store, cache: cache, orch: orch, cfg: cfg,
		graphRenderTimeout: defaultGraphRenderTimeout,
		maxGraphBytes:      defaultMaxGraphBytes,
		maxGraphInFlight:   defaultMaxGraphInFlight,
	}
}

// SetWarmPool attaches the warm-container pool. Optional — when unset every
// session is provisioned cold.
func (h *Handler) SetWarmPool(p *orchestrator.WarmPool) { h.warm = p }

// SetExt attaches optional extension points. Must be called before RegisterRoutes.
func (h *Handler) SetExt(ext *HandlerExt) { h.ext = ext }

// RegisterRoutes mounts all API routes on the given router.
func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Route("/api", func(r chi.Router) {
		// Config (public — client needs to know what features are enabled)
		r.Get("/config", h.GetConfig)

		// Sessions (public — no auth required to create)
		r.Post("/sessions", h.CreateSession)

		// Session management — all require X-Session-Token to prove ownership
		r.Get("/sessions/{id}", h.GetSession)
		r.Patch("/sessions/{id}", h.ExtendSession)
		r.Post("/sessions/{id}/resize", h.ResizeSession)
		r.Post("/sessions/{id}/audio", h.ToggleAudio)
		r.Post("/sessions/{id}/seed", h.ApplySessionSeed)
		r.Get("/sessions/{id}/graph.png", h.GetResourceGraph)
		r.Get("/sessions/{id}/screenshot.png", h.GetScreenshot)
		r.Get("/sessions/{id}/intel", h.GetSessionIntel)
		r.Post("/sessions/{id}/capture/start", h.StartCapture)
		r.Post("/sessions/{id}/capture/stop", h.StopCapture)
		r.Get("/sessions/{id}/capture", h.GetCaptureStatus)
		r.Delete("/sessions/{id}", h.DeleteSession)
		r.Get("/sessions/{id}/network", h.GetSessionNetwork)

		// An AI agent the owner invites into the session (joins through MCP)
		r.Post("/sessions/{id}/agent/invite", h.InviteAgent)
		r.Get("/sessions/{id}/agent", h.GetAgent)
		r.Patch("/sessions/{id}/agent", h.UpdateAgent)
		r.Delete("/sessions/{id}/agent", h.RemoveAgent)
		r.Post("/sessions/{id}/agent/help", h.FinishAgentHelp)

		// Share management for a session
		r.Post("/sessions/{id}/share", h.CreateShare) // deprecated, use /shares
		r.Get("/sessions/{id}/shares", h.ListShares)
		r.Post("/sessions/{id}/shares", h.CreateShare)
		r.Delete("/sessions/{id}/shares/{token}", h.RevokeShare)
	})

	// Share resolver (public — maps token to view-only session)
	r.Get("/api/share/{token}", h.GetShare)

	// Handover link (public — the token lends a session to a person)
	r.Get("/api/handover/{token}", h.GetHandover)
	r.Post("/api/handover/{token}", h.FinishHandover)
	r.Post("/api/handover/{token}/claim", h.ClaimHandover)

	// OpenAPI specification (public)
	r.Get("/api/openapi.json", h.GetOpenAPISpec)
}

// GetConfig returns client-visible feature flags and settings.
func (h *Handler) GetConfig(w http.ResponseWriter, r *http.Request) {
	type optionEntry struct {
		Value string `json:"value"`
		Label string `json:"label"`
	}
	resolutions := make([]optionEntry, len(h.cfg.Resolutions))
	for i, o := range h.cfg.Resolutions {
		resolutions[i] = optionEntry{Value: o.Value, Label: o.Label}
	}
	browsers := make([]optionEntry, len(h.cfg.BrowserOptions))
	for i, o := range h.cfg.BrowserOptions {
		browsers[i] = optionEntry{Value: o.Value, Label: o.Label}
	}
	transports := make([]optionEntry, len(h.cfg.TransportOptions))
	for i, o := range h.cfg.TransportOptions {
		transports[i] = optionEntry{Value: o.Value, Label: o.Label}
	}
	resp := map[string]interface{}{}
	if len(resolutions) > 0 {
		resp["resolutions"] = resolutions
	}
	if len(browsers) > 0 {
		resp["browsers"] = browsers
	}
	if len(transports) > 0 {
		resp["transports"] = transports
	}
	if h.cfg.DefaultTransport != "" {
		resp["default_transport"] = h.cfg.DefaultTransport
	}
	// Isola tab strip / address bar (defaults to enabled when unset).
	isolaTabs := true
	if h.cfg.IsolaTabs != nil {
		isolaTabs = *h.cfg.IsolaTabs
	}
	resp["isola_tabs"] = isolaTabs
	// Session timer flag: when false the client hides countdown/extend and is
	// expected to terminate the session when the owner closes the page.
	resp["timer"] = h.cfg.SessionTimer
	// Concurrent-session cap (ISOLA_MAX_SESSIONS). 0 = unlimited. Lets the client
	// explain a 429 instead of showing a bare error.
	resp["max_sessions"] = h.cfg.MaxSessions
	// On-demand recon (intel.enabled). The viewer hides the recon actions when
	// the operator disabled it.
	resp["intel_enabled"] = h.cfg.IntelEnabled
	// Resource capture (capture.enabled): the viewer hides the Record row when
	// the operator disabled it.
	resp["capture_enabled"] = h.Capture != nil && h.Capture.Enabled()
	// Without MCP no agent can redeem an invite, so the viewer hides the button.
	resp["mcp_enabled"] = h.mcpEnabled()
	// Whether an operator CA bundle is installed for recon. The certificate
	// itself is never exposed.
	resp["intel_ca_configured"] = h.cfg.IntelCAPEM != ""
	// Network capture window (session.network_log_max_entries), so the viewer
	// trims its buffers to the same number the streamer keeps. Omitted when
	// unset; the client falls back to the default.
	if h.cfg.NetworkLogMaxEntries > 0 {
		resp["network_log_max_entries"] = h.cfg.NetworkLogMaxEntries
	}
	// Tor exit-country default (tor.exit_country), so a UI can prefill it. Omitted
	// when unset; a per-session tor_country still overrides it.
	if h.cfg.TorExitCountry != "" {
		resp["tor_exit_country"] = h.cfg.TorExitCountry
	}
	plugins := h.pluginConfig()
	if len(plugins) > 0 {
		resp["plugins"] = plugins
	}
	resp["version"] = version.Version
	resp["commit"] = version.Commit
	resp["build_time"] = version.BuildTime
	if len(h.cfg.APITokens) > 0 {
		resp["create_auth_required"] = true
	}
	respondJSON(w, http.StatusOK, resp)
}

func (h *Handler) CreateSession(w http.ResponseWriter, r *http.Request) {
	if err := h.authorizedForSessionCreate(r); err != nil {
		respondError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	// Every session is anonymous.
	userID := uuid.Nil

	var req models.CreateSessionRequest
	if err := decodeJSON(r, &req); err != nil {
		respondDecodeError(w, err)
		return
	}
	if req.URL == "" {
		respondError(w, http.StatusBadRequest, "url_is_required")
		return
	}
	req.URL = normalizeOrSearch(req.URL)
	// Normalize: prepend https:// if no protocol
	if !strings.HasPrefix(req.URL, "http://") && !strings.HasPrefix(req.URL, "https://") {
		req.URL = "https://" + req.URL
	}
	var validatedTarget *validatedSessionTarget
	if h.cfg.DisableURLValidation {
		parsed, _ := url.Parse(req.URL)
		hostname := ""
		if parsed != nil {
			hostname = parsed.Hostname()
		}
		validatedTarget = &validatedSessionTarget{PinnedHost: hostname}
	} else {
		var err error
		validatedTarget, err = validateSessionURL(req.URL)
		if err != nil {
			host := ""
			if parsed, perr := url.Parse(req.URL); perr == nil {
				host = parsed.Hostname()
			}
			log.Printf("create session: reject host %q: %v", host, err)
			respondErrorMessage(w, http.StatusBadRequest, "invalid_url", err.Error())
			return
		}
	}
	if req.Resolution == "" {
		req.Resolution = h.cfg.Resolution
	}
	// Cap the launch resolution before it reaches the container: the capture
	// framebuffer is w*h*4 bytes, and an oversized one OOM-kills the sandbox
	// as soon as a viewer connects (see Config.ClampResolution).
	req.Resolution = h.cfg.ClampResolution(req.Resolution)

	if req.BrowserType == "" {
		req.BrowserType = h.cfg.BrowserType
	}

	switch req.BrowserTheme {
	case "", "dark", "light", "auto":
	default:
		respondErrorMessage(w, http.StatusBadRequest, "invalid_browser_theme",
			fmt.Sprintf("Browser theme must be dark, light or auto (got %q)", req.BrowserTheme))
		return
	}
	// 0 means "use the default". A negative rate used to be stored verbatim
	// while the encoder ran at 30, so the returned session disagreed with the
	// sandbox; refuse values the capture path cannot honour.
	if req.FrameRate < 0 || req.FrameRate > 120 {
		respondErrorMessage(w, http.StatusBadRequest, "invalid_frame_rate",
			fmt.Sprintf("frame_rate must be between 0 and 120 (got %d)", req.FrameRate))
		return
	}
	if req.BandwidthKbps < 0 {
		respondErrorMessage(w, http.StatusBadRequest, "invalid_bandwidth",
			fmt.Sprintf("bandwidth_kbps must be zero or positive (got %d)", req.BandwidthKbps))
		return
	}

	// Validate browser type
	if !h.cfg.IsBrowserEnabled(req.BrowserType) {
		respondErrorMessage(w, http.StatusBadRequest, "unsupported_browser_type", fmt.Sprintf("Unsupported or disabled browser type: %s (supported: chromium)", req.BrowserType))
		return
	}

	// Tor exit-country pinning (optional). Normalize before the value can reach
	// a container; a malformed code is a client error, not silently ignored.
	torCountry, err := config.NormalizeTorCountry(req.TorCountry)
	if err != nil {
		respondErrorMessage(w, http.StatusBadRequest, "invalid_tor_country", err.Error())
		return
	}
	if !req.TorEnabled {
		// A country only means something with Tor on; drop it so the stored
		// session reflects what actually runs.
		torCountry = ""
	} else if torCountry == "" {
		// No per-request pin: fall back to the server default (tor.exit_country).
		torCountry = h.cfg.TorExitCountry
	}
	req.TorCountry = torCountry

	// Page-visible timezone/locale. Validated here so a typo is a client error
	// instead of a sandbox that silently stays on UTC/en-US; a per-request value
	// overrides the deployment default (session.timezone / session.locale).
	timezone, tzErr := config.NormalizeTimezone(req.Timezone)
	if tzErr != nil {
		respondErrorMessage(w, http.StatusBadRequest, "invalid_timezone", tzErr.Error())
		return
	}
	if timezone == "" {
		timezone = h.cfg.SessionTimezone
	}
	locale, localeErr := config.NormalizeLocale(req.Locale)
	if localeErr != nil {
		respondErrorMessage(w, http.StatusBadRequest, "invalid_locale", localeErr.Error())
		return
	}
	if locale == "" {
		locale = h.cfg.SessionLocale
	}

	restricted := req.Mode == config.ModeRestricted
	if !restricted && req.Mode != "" && req.Mode != config.ModeHostile {
		respondErrorMessage(w, http.StatusBadRequest, "invalid_mode",
			fmt.Sprintf("mode must be hostile or restricted (got %q)", req.Mode))
		return
	}
	// A list on a hostile session is an error, not ignored: the caller would
	// believe in a limit that is not there.
	if !restricted && len(req.AllowedSites) > 0 {
		respondErrorMessage(w, http.StatusBadRequest, "invalid_allowed_sites", "allowed_sites requires mode restricted")
		return
	}
	sites, sitesErr := config.NormalizeSites(req.AllowedSites)
	if sitesErr != nil {
		respondErrorMessage(w, http.StatusBadRequest, "invalid_allowed_sites", sitesErr.Error())
		return
	}
	if !config.SiteAllowed(sites, req.URL) {
		respondError(w, http.StatusBadRequest, "url_outside_allowed_sites")
		return
	}
	sessionMode := ""
	if restricted {
		sessionMode = config.ModeRestricted
	}

	// All sessions use the Isola transport (Electron image).
	req.Transport = "isola"

	// Run session validators (guards + URL policies, composed by main.go from registry)
	if h.ext != nil && h.ext.ValidateSession != nil {
		if err := h.ext.ValidateSession(r.Context(), r, userID, req.Fingerprint, req.URL); err != nil {
			// Rate-limit guards surface as 429; policy rejections (URL
			// allowlist, entitlements) as 403 — the client shouldn't retry
			// a forbidden URL with backoff.
			if strings.HasPrefix(strings.ToLower(err.Error()), "too many requests") {
				respondErrorMessage(w, http.StatusTooManyRequests, "too_many_requests", err.Error())
			} else {
				respondErrorMessage(w, http.StatusForbidden, "forbidden", err.Error())
			}
			return
		}
	}

	// Multiple concurrent anonymous sessions are allowed: a launch no longer
	// tears down the caller's other sessions. The instance-wide cap below
	// (ISOLA_MAX_SESSIONS) is the admission gate instead.

	sessionToken, err := generatePassword(32)
	if err != nil {
		log.Printf("create session: generate session token: %v", err)
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}

	// Expiry starts when running; duration 0 with the timer disabled means unlimited.
	sessionDuration := h.sessionDuration()

	// Create session in DB (expiry set later when container is ready)
	session := &models.Session{
		ID:           uuid.New(),
		UserID:       userID,
		Status:       models.SessionStatusProvisioning,
		TargetURL:    req.URL,
		Resolution:   req.Resolution,
		FrameRate:    req.FrameRate,
		BrowserType:  req.BrowserType,
		TorEnabled:   req.TorEnabled,
		TorCountry:   req.TorCountry,
		Timezone:     timezone,
		Locale:       locale,
		Mode:         sessionMode,
		AllowedSites: sites,
	}

	// Admission control: refuse once the configured concurrent-session cap is
	// reached. The check and the insert are atomic, so simultaneous launches
	// cannot overshoot the cap. 0 = unlimited.
	if err := h.store.CreateSessionIfCapacity(r.Context(), session, h.cfg.MaxSessions); err != nil {
		if errors.Is(err, store.ErrMaxSessionsReached) {
			// Tell a waiting client how long to back off before retrying; the UI
			// retries a few times before it gives up.
			w.Header().Set("Retry-After", "5")
			respondError(w, http.StatusTooManyRequests, "max_sessions_reached")
			return
		}
		log.Printf("create session: db insert: %v", err)
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if err := h.cache.Set(r.Context(), controlTokenKey(session.ID.String()), sessionToken, provisioningTokenTTL(sessionDuration)); err != nil {
		log.Printf("create session: failed to store session token: %v", err)
		h.store.TerminateSession(r.Context(), session.ID)
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	// Start container asynchronously (use background context since request ctx is canceled after response)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("create session: goroutine panic for %s: %v", session.ID.String(), r)
				h.markSessionFailed(context.Background(), session.ID, "create_failed")
			}
		}()

		// Tor sessions wait on a circuit first (up to 45s, 60s pinned): budget must cover it.
		bgCtx, cancel := context.WithTimeout(
			context.Background(),
			streamReadyTimeout(req.TorEnabled, req.TorCountry)+30*time.Second,
		)
		defer cancel()
		browserTheme := req.BrowserTheme
		if browserTheme == "" {
			if h.cfg.BrowserTheme == "auto" {
				browserTheme = "dark"
			} else {
				browserTheme = h.cfg.BrowserTheme
			}
		}

		createStart := time.Now()
		effectiveFPS := req.FrameRate
		if effectiveFPS <= 0 {
			effectiveFPS = 30
		}
		var info *orchestrator.SessionInfo
		warmed := false
		// Warm containers are hostile: the certificate flag and the site list are
		// fixed when a container starts, so a restricted session starts its own.
		if !restricted {
			info, warmed = h.claimWarmContainer(bgCtx, session.ID.String(), req.URL, req.Resolution, browserTheme, userID.String(), effectiveFPS, req.TorEnabled, req.TorCountry, req.BandwidthKbps, timezone, locale, validatedTarget)
		}
		if !warmed {
			var err error
			info, err = h.orch.CreateSession(bgCtx, orchestrator.CreateSessionParams{
				SessionID:     session.ID.String(),
				UserID:        userID.String(),
				TargetURL:     req.URL,
				Resolution:    req.Resolution,
				BrowserType:   req.BrowserType,
				PinnedHost:    validatedTarget.PinnedHost,
				PinnedIP:      validatedTarget.PinnedIP,
				BrowserTheme:  browserTheme,
				BrowserFlags:  h.cfg.BrowserFlagsFor(req.BrowserType),
				StreamMode:    "isola",
				AudioEnabled:  req.AudioEnabled == nil || *req.AudioEnabled, // default true: the viewer's audio button can always turn capture on
				BandwidthKbps: req.BandwidthKbps,
				FrameRate: func() int {
					if req.FrameRate > 0 {
						return req.FrameRate
					}
					return 30
				}(),
				TorEnabled:   req.TorEnabled,
				TorCountry:   req.TorCountry,
				Timezone:     timezone,
				Locale:       locale,
				Restricted:   restricted,
				AllowedSites: sites,
				// Capture CDP events at creation so the panel can toggle on later (env can't change after launch).
				NetworkMonitor: true,
				// Capture window: the streamer drops the oldest entries past this
				// count and the viewer trims to the same number. Baked in at launch
				// because container env cannot change afterwards.
				NetworkLogMaxEntries: h.cfg.NetworkLogMaxEntries,
				IntelEnabled:         h.cfg.IntelEnabled,
				IntelCAPEM:           h.cfg.IntelCAPEM,
				SessionCAPEM:         h.cfg.SessionCAPEM,
				DockerImage:          h.cfg.SessionImage(),
				DNSMode:              h.cfg.DNSMode,
				DNSServers:           h.cfg.DNSServers,
			})
			if err != nil {
				log.Printf("create session: orchestrator error: %v", err)
				h.markSessionFailed(bgCtx, session.ID, sessionCreateErrorCode(err))
				return
			}
		}

		// If the owner deleted the session mid-launch, reap the container ourselves — DeleteSession cannot.
		if cur, gerr := h.store.GetSession(bgCtx, session.ID); gerr != nil || cur == nil || cur.Status != models.SessionStatusProvisioning {
			log.Printf("create session: %s left provisioning during creation, tearing down container", session.ID)
			if terr := h.orch.TerminateSession(bgCtx, info.ContainerID); terr != nil {
				log.Printf("create session: terminate cancelled container: %v", terr)
			}
			return
		}
		log.Printf("create session: container ready warm=%v took=%v", warmed, time.Since(createStart))

		// Wait for stream to be ready before marking session as running. Warm
		// claims skip this: the pool probed the stream right before handing the
		// container over.
		streamMode := "isola"
		if !warmed {
			err := h.orch.WaitForStream(bgCtx, info.ContainerID, info.Host, info.Port, streamMode, req.BrowserType, streamReadyTimeout(req.TorEnabled, req.TorCountry))
			if err == nil && restricted {
				err = h.orch.ConfirmRestricted(bgCtx, info.Host, info.Port, sites)
			}
			if err != nil {
				log.Printf("create session: %v", err)
				failSess := *session
				failSess.ContainerID = info.ContainerID
				failSess.ContainerHost = info.Host
				failSess.ContainerPort = info.Port
				h.orch.FinalizeRunningSession(bgCtx, h.store, h.cache, &failSess)
				h.markSessionFailed(bgCtx, session.ID, sessionCreateErrorCode(err))
				return
			}
		}

		// Tor sessions record the exit relay the circuit actually uses (the
		// requested country is only a pin). Best effort: an unknown exit leaves
		// the fields empty rather than failing the launch.
		if req.TorEnabled {
			if exit, ok := h.orch.TorExit(bgCtx, info.ContainerID); ok {
				if raw, err := json.Marshal(exit); err == nil {
					h.cache.Set(bgCtx, fmt.Sprintf("session:%s:tor_exit", session.ID.String()), string(raw), sessionDuration)
				}
			} else {
				log.Printf("create session: tor exit unknown session=%s", session.ID.String())
			}
		}

		// Cache before "running": the frontend connects WS on seeing running.
		key := fmt.Sprintf("session:%s", session.ID.String())
		streamAddr := net.JoinHostPort(info.Host, fmt.Sprintf("%d", info.Port))
		h.cache.Set(bgCtx, key, streamAddr, sessionDuration)
		cacheAddr, cacheErr := h.cache.Get(bgCtx, key)
		_ = cacheAddr
		_ = cacheErr

		// Store CDP address when available (separate key for proxy CDP routing)
		if info.CdpPort > 0 {
			cdpKey := fmt.Sprintf("session:%s:cdp", session.ID.String())
			cdpAddr := net.JoinHostPort(info.Host, fmt.Sprintf("%d", info.CdpPort))
			h.cache.Set(bgCtx, cdpKey, cdpAddr, sessionDuration)
		}

		// Store transport type in the cache so GetSession can return it
		transportKey := fmt.Sprintf("session:%s:transport", session.ID.String())
		h.cache.Set(bgCtx, transportKey, streamMode, sessionDuration)

		// Unlimited sessions: the control token lives as long as the session.
		if sessionDuration <= 0 {
			h.cache.Persist(bgCtx, controlTokenKey(session.ID.String()))
		} else {
			applySessionTTL(bgCtx, h.cache, controlTokenKey(session.ID.String()), provisioningTokenTTL(sessionDuration))
		}

		// Activate session: mark running + set expiry to NOW + sessionDuration
		if err := h.store.ActivateSession(bgCtx, session.ID, info.ContainerID, info.Host, info.Port, sessionDuration); err != nil {
			// Clean up the cache keys we just set. Activation is refused when
			// the row left provisioning (deleted mid-create), so the container
			// has no owner left: stop it here rather than leak it.
			h.cache.Del(bgCtx, key, transportKey,
				fmt.Sprintf("session:%s:cdp", session.ID.String()),
				controlTokenKey(session.ID.String()))
			log.Printf("create session: activate error: %v", err)
			if terr := h.orch.TerminateSession(bgCtx, info.ContainerID); terr != nil {
				log.Printf("create session: terminate container after activation failure: %v", terr)
			}
			return
		}

		// Notify extensions (session hooks + audit, composed by main.go from registry)
		if h.ext != nil && h.ext.OnSessionReady != nil {
			h.ext.OnSessionReady(bgCtx, SessionEvent{
				SessionID:   session.ID.String(),
				UserID:      userID.String(),
				ContainerID: info.ContainerID,
				TargetURL:   req.URL,
				BrowserType: req.BrowserType,
				Host:        info.Host,
				Port:        info.Port,
				CdpPort:     info.CdpPort,
			})
		}
	}()

	transport := "isola"

	cdpURL := fmt.Sprintf("/ws/%s?channel=input", session.ID.String())

	setSensitiveNoStore(w)
	respondJSON(w, http.StatusAccepted, models.CreateSessionResponse{
		ID:           session.ID.String(),
		SessionToken: sessionToken,
		WsURL:        fmt.Sprintf("/ws/%s", session.ID.String()),
		CdpURL:       cdpURL,
		BandwidthKbps: func() int {
			if req.BandwidthKbps > 0 {
				return req.BandwidthKbps
			}
			return 8000
		}(),
		Transport: transport,
		Status:    models.SessionStatusProvisioning,
		// ExpiresAt / RemainingMin / ExtendAvailable set once browser is running
	})
}

// markSessionFailed records a create-path failure: the row becomes error and
// carries the stable reason surfaced as error_code on GET /api/sessions/{id}.
func (h *Handler) markSessionFailed(ctx context.Context, id uuid.UUID, code string) {
	if err := h.store.MarkSessionFailed(ctx, id, code); err != nil {
		log.Printf("create session: failed to record failure %q: %v", code, err)
	}
}

// sessionCreateErrorCode maps a launch failure to the stable reason stored on
// the session row. A publish-path failure is not a dead sandbox: the container
// can be alive inside while the host cannot dial it.
func sessionCreateErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, orchestrator.ErrPublishUnreachable):
		return "sandbox_publish_unreachable"
	case errors.Is(err, orchestrator.ErrSandboxExited):
		return "sandbox_exited"
	case errors.Is(err, orchestrator.ErrModeUnsupported):
		return "mode_unsupported"
	default:
		return "create_failed"
	}
}

// claimWarmContainer serves a session from the warm pool when the request is
// eligible (exact resolution/fps/tor match, no bandwidth override — env is
// baked). Theme, timezone and locale are applied over CDP after the claim
// instead of being matched, so a light-theme request still claims a
// dark-baked container. Tor is not a refusal: the pool keeps Tor-baked slots, because
// a running container's Tor wiring (proxy + egress scoping) cannot be changed
// after boot. Warm claims lose the --add-host DNS pin; the container egress
// firewall remains the primary SSRF control. false = fall back to cold.
func (h *Handler) claimWarmContainer(
	ctx context.Context,
	sessionID, targetURL, resolution, theme, userID string,
	effectiveFPS int,
	torEnabled bool,
	torCountry string,
	bandwidthKbps int,
	timezone, locale string,
	target *validatedSessionTarget,
) (*orchestrator.SessionInfo, bool) {
	if h.warm == nil || h.warm.Disabled() {
		return nil, false
	}
	// Guard for settings baked at container creation that this request cannot
	// override. Timezone/locale are not in this set: they are re-applied over
	// CDP below, so a random per-launch identity still gets a warm claim.
	if bandwidthKbps > 0 {
		return nil, false
	}

	// Claim only returns a container whose resolution, frame rate and Tor mode
	// match the request exactly, so no reshape is needed here.
	info, _ := h.warm.Claim(ctx, resolution, effectiveFPS, torEnabled, torCountry)
	if info == nil {
		return nil, false
	}

	if target != nil && target.PinnedIP != "" {
		h.warmPinWarnOnce.Do(func() {
			log.Printf("create session: warm claim with pinned host=%s (firewall is ssrf control)", target.PinnedHost)
		})
	}

	// Give the container this session's page-visible identity. The pool baked
	// its own zone/locale into the container env, which the streamer read at
	// boot; applying the request's values now is what keeps a random launch
	// from needing a cold start. Before navigate, so the first document already
	// carries the right Accept-Language.
	identCtx, identCancel := context.WithTimeout(ctx, 5*time.Second)
	identErr := h.orch.ApplyIdentity(identCtx, info.Host, info.Port, timezone, locale, theme)
	identCancel()
	if identErr != nil {
		log.Printf("create session: warm identity apply failed, cold fallback: %v", identErr)
		if err := h.orch.TerminateSession(context.Background(), info.ContainerID); err != nil {
			log.Printf("create session: warm container teardown failed: %v", err)
		}
		return nil, false
	}

	// Point the browser at the session's URL. On failure the container is
	// unusable as this session — tear it down and take the cold path so the
	// user never lands on a warm-but-wrong page.
	navCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := h.warm.Navigate(navCtx, info.Host, info.Port, targetURL); err != nil {
		log.Printf("create session: warm navigate failed, cold fallback: %v", err)
		if errors.Is(err, orchestrator.ErrNavigateUnsupported) {
			// The running browser image predates the warm-pool endpoint: stop
			// serving claims so the next user does not pay this fallback too.
			h.warm.NotifyNavigateDisabled()
		}
		if err := h.orch.TerminateSession(context.Background(), info.ContainerID); err != nil {
			log.Printf("create session: warm container teardown failed: %v", err)
		}
		return nil, false
	}
	log.Printf("create session: warm container %s claimed for session %s (user %s, target %s)",
		info.ContainerID[:12], sessionID, userID, targetURL)
	return info, true
}

// torBootstrapBudget mirrors TOR_BOOTSTRAP_SECS in
// browsers/browser-node-electron/entrypoint.sh for a session with no exit
// country pinned; the pinned gate is 60s. Change both together.
const torBootstrapBudget = 45 * time.Second

// streamReadyTimeout adds the Tor circuit gate's budget (45s, 60s when pinned
// to an exit country) to the streamer's own start budget. The two must stay in
// that order: the gate runs before the streamer starts, so a streamer deadline
// shorter than gate+start would cut off a Tor bootstrap the gate would still
// have accepted. Measured bootstraps on this host: 9s, 10s, 24s — the old 30s
// gate expired mid-bootstrap and killed the container.
func streamReadyTimeout(torEnabled bool, torCountry string) time.Duration {
	const streamerStart = 30 * time.Second
	if !torEnabled {
		return streamerStart
	}
	if torCountry != "" {
		return 60*time.Second + streamerStart
	}
	return torBootstrapBudget + streamerStart
}

func (h *Handler) GetSession(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid_session_id")
		return
	}

	session, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if session == nil {
		respondError(w, http.StatusNotFound, "session_not_found")
		return
	}

	ownerAuthorized, err := h.authorizeSessionOwner(r, session)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	requestHasToken := extractSessionToken(r) != ""
	if !ownerAuthorized {
		// A session row carries the container address and the page identity, so
		// it is owner-only. The one exception below is a genuine token recovery:
		// an anonymous session whose control token is gone accepts any presented
		// token and issues a fresh one. Knowing the id alone is never sufficient
		// (docs/security.md); a wrong token is refused rather than downgraded to
		// a view-only share link.
		recoverable := session.UserID == uuid.Nil &&
			session.Status == models.SessionStatusRunning &&
			requestHasToken
		if !recoverable {
			respondError(w, http.StatusForbidden, "session_does_not_belong_to_you")
			return
		}
	}

	// Attach wsUrl and timing info
	type sessionWithMeta struct {
		models.Session
		SessionToken    string `json:"session_token,omitempty"`
		WsURL           string `json:"ws_url"`
		CdpURL          string `json:"cdp_url,omitempty"`
		RemainingMin    int    `json:"remaining_min"`
		ExtendAvailable bool   `json:"extend_available"`
		MaxExpiresAt    string `json:"max_expires_at,omitempty"`
		ViewerCount     int    `json:"viewer_count"`
		// When true, the sandbox was launched with CDP Network/Runtime capture
		// enabled — the viewer can surface a toggle for the traffic panel.
		// Currently always true for isola transport.
		NetworkMonitor bool `json:"network_monitor"`
		// Exit relay of a Tor session's circuit, as read when the session became
		// ready. Empty when unknown. Not refreshed afterwards: Tor may rotate
		// circuits, so the value is the exit at session start.
		TorExitIP      string `json:"tor_exit_ip,omitempty"`
		TorExitCountry string `json:"tor_exit_country,omitempty"`
	}

	// Populate transport from the cache (set at session activation time)
	transportKey := fmt.Sprintf("session:%s:transport", session.ID.String())
	if t, err := h.cache.Get(r.Context(), transportKey); err == nil {
		session.Transport = t
	} else if session.Transport == "" {
		session.Transport = "isola"
	}

	var torExitIP, torExitCountry string
	if session.TorEnabled {
		if raw, err := h.cache.Get(r.Context(), fmt.Sprintf("session:%s:tor_exit", session.ID.String())); err == nil {
			var exit models.TorExit
			if json.Unmarshal([]byte(raw), &exit) == nil {
				torExitIP, torExitCountry = exit.IP, exit.Country
			}
		}
	}

	remainingMin := 0
	extendAvailable := false
	maxExpiry := session.CreatedAt.Add(time.Duration(h.cfg.SessionMaxMin) * time.Minute)
	maxExpiryStr := maxExpiry.Format(time.RFC3339)

	if session.ExpiresAt == nil {
		// Unlimited session (default_min=0): no countdown, no extend.
		remainingMin = -1
		maxExpiryStr = ""
	} else if session.Status == models.SessionStatusRunning {
		remaining := time.Until(*session.ExpiresAt)
		remainingMin = int(remaining.Minutes())
		if remainingMin < 0 {
			remainingMin = 0
		}
		extendAvailable = session.ExpiresAt.Before(maxExpiry)
	}

	sessionToken := ""
	if ownerAuthorized {
		sessionToken, err = h.getControlToken(r.Context(), session.ID.String())
		if err != nil {
			respondError(w, http.StatusInternalServerError, "internal_error")
			return
		}
	} else {
		// The recoverable branch admitted above: hand out a control token only
		// when the stored one is genuinely gone. Returning a live one would let
		// anyone who saw the session id take over the session.
		existing, getErr := h.getControlToken(r.Context(), session.ID.String())
		if getErr != nil {
			respondError(w, http.StatusInternalServerError, "internal_error")
			return
		}
		if existing != "" {
			respondError(w, http.StatusForbidden, "session_does_not_belong_to_you")
			return
		}
		sessionToken, err = h.ensureControlToken(r.Context(), session)
		if err != nil {
			respondError(w, http.StatusInternalServerError, "internal_error")
			return
		}
	}

	setSensitiveNoStore(w)
	respondJSON(w, http.StatusOK, sessionWithMeta{
		Session:         *session,
		SessionToken:    sessionToken,
		WsURL:           fmt.Sprintf("/ws/%s", session.ID.String()),
		CdpURL:          fmt.Sprintf("/ws/%s?channel=input", session.ID.String()),
		RemainingMin:    remainingMin,
		ExtendAvailable: extendAvailable,
		MaxExpiresAt:    maxExpiryStr,
		ViewerCount:     getViewerCount(r.Context(), h.cache, session.ID.String()),
		// Network capture is always on for Isola (in-viewer panel toggle).
		NetworkMonitor: true,
		TorExitIP:      torExitIP,
		TorExitCountry: torExitCountry,
	})
}

func (h *Handler) DeleteSession(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid_session_id")
		return
	}

	session, err := h.store.GetSession(r.Context(), id)
	if err != nil || session == nil {
		respondError(w, http.StatusNotFound, "session_not_found")
		return
	}
	// Idempotent delete: finalization drops the control token, so a retried
	// DELETE can no longer prove ownership of a session it already ended.
	// Answering 403 told a client it did not own its own session.
	if session.Status == models.SessionStatusTerminated {
		setSensitiveNoStore(w)
		respondJSON(w, http.StatusOK, map[string]string{"status": models.SessionStatusTerminated})
		return
	}
	ownerAuthorized, err := h.authorizeSessionOwner(r, session)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if !ownerAuthorized {
		respondError(w, http.StatusForbidden, "session_does_not_belong_to_you")
		return
	}

	// Terminate container + clear caches + hooks (shared with background reapers).
	// Detached from the request: a client that hangs up mid-delete must not
	// cancel `docker stop` and leave a live container behind a terminated row.
	teardownCtx, cancelTeardown := context.WithTimeout(context.WithoutCancel(r.Context()), 60*time.Second)
	defer cancelTeardown()
	// The capture pull and `docker stop` can outlast the server's 15s WriteTimeout,
	// which would drop the response of a delete that succeeded.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(65 * time.Second))
	h.orch.FinalizeRunningSession(teardownCtx, h.store, h.cache, session)

	respondJSON(w, http.StatusOK, map[string]string{"status": models.SessionStatusTerminated})
}

// OnBackgroundSessionEnd is wired into the orchestrator for expiry/idle/health termination.
func (h *Handler) OnBackgroundSessionEnd(ctx context.Context, sess *models.Session) {
	if sess == nil {
		return
	}
	userIDStr := "anonymous"
	if sess.UserID != uuid.Nil {
		userIDStr = sess.UserID.String()
	}
	if h.ext != nil && h.ext.OnSessionDeleted != nil {
		h.ext.OnSessionDeleted(ctx, SessionEvent{
			SessionID:   sess.ID.String(),
			UserID:      userIDStr,
			ContainerID: sess.ContainerID,
			TargetURL:   sess.TargetURL,
			BrowserType: sess.BrowserType,
		})
	}
}

func (h *Handler) ExtendSession(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid_session_id")
		return
	}

	session, err := h.store.GetSession(r.Context(), id)
	if err != nil || session == nil || session.Status != models.SessionStatusRunning {
		respondError(w, http.StatusNotFound, "session_not_found")
		return
	}
	ownerAuthorized, err := h.authorizeSessionOwner(r, session)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if !ownerAuthorized {
		respondError(w, http.StatusForbidden, "session_does_not_belong_to_you")
		return
	}

	// Unlimited sessions have no expiry to extend.
	if session.ExpiresAt == nil {
		respondError(w, http.StatusBadRequest, "session_unlimited")
		return
	}

	maxExpiry := session.CreatedAt.Add(time.Duration(h.cfg.SessionMaxMin) * time.Minute)

	// Current expiry or now if already expired
	baseTime := time.Now()
	if session.ExpiresAt.After(baseTime) {
		baseTime = *session.ExpiresAt
	}

	newExpiry := baseTime.Add(time.Duration(h.cfg.SessionExtendMin) * time.Minute)

	// Cap at max expiry
	if newExpiry.After(maxExpiry) {
		newExpiry = maxExpiry
	}

	if err := h.store.ExtendExpiry(r.Context(), id, newExpiry, maxExpiry); err != nil {
		respondError(w, http.StatusInternalServerError, "extend_failed")
		return
	}

	// Update the cache TTL
	remaining := time.Until(newExpiry)
	if remaining > 0 {
		applySessionTTL(r.Context(), h.cache, fmt.Sprintf("session:%s", session.ID.String()), remaining)
		applySessionTTL(r.Context(), h.cache, fmt.Sprintf("session:%s:transport", session.ID.String()), remaining)
		applySessionTTL(r.Context(), h.cache, fmt.Sprintf("session:%s:tor_exit", session.ID.String()), remaining)
		applySessionTTL(r.Context(), h.cache, controlTokenKey(session.ID.String()), remaining)

		// Share links live as long as the session.
		sharesKey := sessionSharesKey(session.ID.String())
		tokens, _ := h.cache.SMembers(r.Context(), sharesKey)
		for _, token := range tokens {
			applySessionTTL(r.Context(), h.cache, shareTokenKey(token), remaining)
			h.cache.HSet(r.Context(), shareMetaKey(token), "expires_at", newExpiry.Format(time.RFC3339))
			applySessionTTL(r.Context(), h.cache, shareMetaKey(token), remaining)
		}
		applySessionTTL(r.Context(), h.cache, sharesKey, remaining)
	}

	remainingMin := int(remaining.Minutes())
	if remainingMin < 0 {
		remainingMin = 0
	}

	respondJSON(w, http.StatusOK, models.ExtendSessionResponse{
		Status:          string(session.Status),
		ExpiresAt:       newExpiry.Format(time.RFC3339),
		MaxExpiresAt:    maxExpiry.Format(time.RFC3339),
		RemainingMin:    remainingMin,
		ExtendAvailable: newExpiry.Before(maxExpiry),
		ViewerCount:     getViewerCount(r.Context(), h.cache, session.ID.String()),
	})
}

// ClampResizeRequest clamps a resize request to the session's launch resolution.
func ClampResizeRequest(reqWidth, reqHeight int, sessionResolution string) (int, int, bool, error) {
	if reqWidth < 64 || reqHeight < 64 {
		return 0, 0, false, fmt.Errorf("width and height must be at least 64")
	}

	maxWidth, maxHeight := reqWidth, reqHeight
	if sessionResolution == "" {
		return 0, 0, false, fmt.Errorf("session has no launch resolution recorded")
	}
	if _, err := fmt.Sscanf(sessionResolution, "%dx%d", &maxWidth, &maxHeight); err != nil {
		return 0, 0, false, fmt.Errorf("invalid session resolution %q", sessionResolution)
	}

	clamped := false
	if reqWidth > maxWidth {
		reqWidth = maxWidth
		clamped = true
	}
	if reqHeight > maxHeight {
		reqHeight = maxHeight
		clamped = true
	}
	return reqWidth, reqHeight, clamped, nil
}

// ResizeSession handles POST /api/sessions/{id}/resize.
func (h *Handler) ResizeSession(w http.ResponseWriter, r *http.Request) {
	session, ok := h.ownedRunningSession(w, r)
	if !ok {
		return
	}
	if session.ContainerHost == "" || session.ContainerPort == 0 {
		respondError(w, http.StatusConflict, "container_not_ready")
		return
	}

	var req struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	}
	if err := decodeJSON(r, &req); err != nil {
		respondDecodeError(w, err)
		return
	}

	effectiveW, effectiveH, clamped, clampErr := ClampResizeRequest(req.Width, req.Height, session.Resolution)
	if clampErr != nil {
		respondErrorMessage(w, http.StatusBadRequest, "invalid_resolution", clampErr.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := h.orch.ResizeSessionDisplay(ctx, session.ContainerHost, session.ContainerPort, effectiveW, effectiveH); err != nil {
		log.Printf("resize session: orchestrator error: %v", err)
		respondError(w, http.StatusInternalServerError, "resize_failed")
		return
	}

	if clamped {
		log.Printf("resize session: clamped %dx%d -> %dx%d (session launch resolution %s)",
			req.Width, req.Height, effectiveW, effectiveH, session.Resolution)
	}

	respondJSON(w, http.StatusOK, map[string]any{
		"requested_width":  req.Width,
		"requested_height": req.Height,
		"width":            effectiveW,
		"height":           effectiveH,
		"clamped":          clamped,
	})
}

const (
	// Below the API-group 60s timeout so the handler reports 504, not the middleware's cutoff.
	defaultGraphRenderTimeout = 45 * time.Second
	// defaultMaxGraphBytes caps one PNG. A real capture renders a few MB; the
	// cap turns a runaway render into 502 instead of buffering without bound.
	defaultMaxGraphBytes = 32 << 20
	// defaultMaxGraphInFlight serialises renders per session. Render cost grows
	// with the capture size and the sandbox is memory-capped, so concurrent
	// renders are what push it into the OOM killer.
	defaultMaxGraphInFlight = 1
)

// acquireGraphSlot reserves one render slot for a session.
func (h *Handler) acquireGraphSlot(id uuid.UUID) bool {
	if h.maxGraphInFlight <= 0 {
		return true
	}
	h.graphMu.Lock()
	defer h.graphMu.Unlock()
	if h.graphInFlightBy == nil {
		h.graphInFlightBy = make(map[uuid.UUID]int)
	}
	if h.graphInFlightBy[id] >= h.maxGraphInFlight {
		return false
	}
	h.graphInFlightBy[id]++
	return true
}

// releaseGraphSlot returns a slot taken by acquireGraphSlot.
func (h *Handler) releaseGraphSlot(id uuid.UUID) {
	if h.maxGraphInFlight <= 0 {
		return
	}
	h.graphMu.Lock()
	defer h.graphMu.Unlock()
	if n := h.graphInFlightBy[id] - 1; n > 0 {
		h.graphInFlightBy[id] = n
	} else {
		delete(h.graphInFlightBy, id)
	}
}

// GetResourceGraph proxies the streamer's render; options are validated here
// and the body buffered before the status line so a mid-transfer failure is not a full PNG.
func (h *Handler) GetResourceGraph(w http.ResponseWriter, r *http.Request) {
	// A starting session answers 409 (not 404); a finished one 404 before ownership.
	session, ok := h.ownedActiveSession(w, r)
	if !ok {
		return
	}
	addr, ok := h.sessionContainerAddr(w, r, session)
	if !ok {
		return
	}

	opts, err := graphopts.Parse(r.URL.Query())
	if err != nil {
		respondErrorMessage(w, http.StatusBadRequest, "invalid_graph_options", err.Error())
		return
	}

	if !h.acquireGraphSlot(session.ID) {
		w.Header().Set("Retry-After", "1")
		respondError(w, http.StatusTooManyRequests, "graph_render_busy")
		return
	}
	slotHeld := true
	defer func() {
		if slotHeld {
			h.releaseGraphSlot(session.ID)
		}
	}()

	upstream := "http://" + addr + "/graph.png?" + opts.Query().Encode()
	ctx, cancel := context.WithTimeout(r.Context(), h.graphRenderTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream, nil)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			log.Printf("resource graph: render timed out after %v", h.graphRenderTimeout)
			respondError(w, http.StatusGatewayTimeout, "graph_render_timeout")
			return
		}
		log.Printf("resource graph: streamer request: %v", err)
		respondError(w, http.StatusBadGateway, "graph_render_failed")
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		reason, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		drainBody(resp.Body)
		switch {
		case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity:
			respondErrorMessage(w, http.StatusBadRequest, "invalid_graph_options", strings.TrimSpace(string(reason)))
		case resp.StatusCode == http.StatusTooManyRequests:
			w.Header().Set("Retry-After", "1")
			respondError(w, http.StatusTooManyRequests, "graph_render_busy")
		default:
			log.Printf("resource graph: streamer returned %d: %s", resp.StatusCode, strings.TrimSpace(string(reason)))
			respondErrorMessage(w, http.StatusBadGateway, "graph_render_failed",
				fmt.Sprintf("renderer returned HTTP %d", resp.StatusCode))
		}
		return
	}

	// Buffer before committing the status: a truncated read becomes a 502, not
	// a 200 that a client cannot tell from a complete image. The limit also
	// caps what one render can pin in the control plane.
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.LimitReader(resp.Body, h.maxGraphBytes+1))
	if err != nil {
		log.Printf("resource graph: read body: %v", err)
		respondError(w, http.StatusBadGateway, "graph_render_failed")
		return
	}
	if n > h.maxGraphBytes {
		log.Printf("resource graph: response exceeded %d bytes", h.maxGraphBytes)
		respondErrorMessage(w, http.StatusBadGateway, "graph_render_failed",
			fmt.Sprintf("rendered image exceeds %d MiB; retry with a smaller scale or expand=collapsed", h.maxGraphBytes>>20))
		return
	}

	// The render is finished; free the slot before writing to the client so a
	// slow reader cannot block this session's next render.
	h.releaseGraphSlot(session.ID)
	slotHeld = false

	// The image is a snapshot of a live capture: never cache it.
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	setSensitiveNoStore(w)
	// Extend the write deadline for this route only: the render is already bounded.
	writeDeadline := time.Now().Add(h.graphRenderTimeout + 30*time.Second)
	if err := http.NewResponseController(w).SetWriteDeadline(writeDeadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		log.Printf("resource graph: extend write deadline: %v", err)
	}
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(buf.Bytes()); err != nil {
		log.Printf("resource graph: write body: %v", err)
	}
}

// drainBody reads a bounded remainder of an upstream body so the connection
// can be reused instead of dropped after an error response.
func drainBody(body io.Reader) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 32<<10))
}

// ToggleAudio handles POST /api/sessions/{id}/audio to toggle Opus audio capture on/off.
func (h *Handler) ToggleAudio(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		log.Printf("audio toggle: bad session id: %v", err)
		respondError(w, http.StatusBadRequest, "invalid_session_id")
		return
	}

	session, err := h.store.GetSession(r.Context(), id)
	if err != nil || session == nil || session.Status != models.SessionStatusRunning {
		ss := "nil"
		if session != nil {
			ss = string(session.Status)
		}
		log.Printf("audio toggle: session not running (err=%v, status=%s)", err, ss)
		respondError(w, http.StatusNotFound, "session_not_found")
		return
	}

	// Populate transport from the cache (mirrors GetSession's lookup — the
	// Transport field is stored in the cache at session activation time, not in
	// the DB row).
	if session.Transport == "" {
		transportKey := fmt.Sprintf("session:%s:transport", session.ID.String())
		if t, err := h.cache.Get(r.Context(), transportKey); err == nil {
			session.Transport = t
		}
	}
	ownerAuthorized, err := h.authorizeSessionOwner(r, session)
	if err != nil {
		log.Printf("audio toggle: authorizeSessionOwner error: %v", err)
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if !ownerAuthorized {
		log.Printf("audio toggle: owner not authorized for session %v", session.UserID)
		respondError(w, http.StatusForbidden, "session_does_not_belong_to_you")
		return
	}
	if session.Transport != "" && session.Transport != "isola" {
		log.Printf("audio toggle: transport is %q, not isola", session.Transport)
		respondError(w, http.StatusBadRequest, "audio_unsupported")
		return
	}
	if session.ContainerHost == "" || session.ContainerPort == 0 {
		log.Printf("audio toggle: container not ready (host=%q, port=%d)", session.ContainerHost, session.ContainerPort)
		respondError(w, http.StatusConflict, "container_not_ready")
		return
	}

	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		log.Printf("audio toggle: json decode error: %v", err)
		respondDecodeError(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := h.orch.AudioToggle(ctx, session.ContainerHost, session.ContainerPort, req.Enabled); err != nil {
		log.Printf("audio toggle: orchestrator error: %v", err)
		respondError(w, http.StatusInternalServerError, "audio_toggle_failed")
		return
	}

	respondJSON(w, http.StatusOK, map[string]any{"audio_enabled": req.Enabled})
}

// GetOpenAPISpec serves the OpenAPI 3.0 specification for the API.
func (h *Handler) GetOpenAPISpec(w http.ResponseWriter, r *http.Request) {
	spec := getOpenAPISpec()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(http.StatusOK)
	w.Write(spec)
}

// CreateShare generates a secure share token for a view-only session link.
func (h *Handler) CreateShare(w http.ResponseWriter, r *http.Request) {
	// ownedActiveSession parses the id (400), proves ownership first (403),
	// answers 409 while the container is still provisioning (a share is
	// meaningless before the page runs), and 404 for anything finished.
	session, ok := h.ownedActiveSession(w, r)
	if !ok {
		return
	}

	// Generate random 16-byte token (32 hex chars)
	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		respondError(w, http.StatusInternalServerError, "failed_to_generate_share_token")
		return
	}
	token := hex.EncodeToString(tokenBytes)

	// Store in the cache: share:{token} → sessionID, TTL = remaining session time
	remaining := shareTTL(session)
	now := time.Now()
	key := shareTokenKey(token)
	h.cache.Set(r.Context(), key, session.ID.String(), remaining)

	// Store share metadata in a hash so we can list/revoke shares per session
	shareMetaKey := shareMetaKey(token)
	h.cache.HSet(r.Context(), shareMetaKey,
		"created_at", now.Format(time.RFC3339),
		"expires_at", now.Add(remaining).Format(time.RFC3339),
	)
	h.cache.Expire(r.Context(), shareMetaKey, remaining)

	// Add token to session's shares set for listing
	sessionSharesKey := fmt.Sprintf("session:%s:shares", session.ID.String())
	h.cache.SAdd(r.Context(), sessionSharesKey, token)
	h.cache.Expire(r.Context(), sessionSharesKey, remaining)

	shareURL := fmt.Sprintf("%s/share/%s", publicAppBaseURL(r, h.cfg.CORSOrigin), token)

	setSensitiveNoStore(w)
	respondJSON(w, http.StatusCreated, models.ShareResponse{
		Token:    token,
		ShareURL: shareURL,
	})
}

// ListShares returns all active share tokens for a session.
func (h *Handler) ListShares(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid_session_id")
		return
	}

	session, err := h.store.GetSession(r.Context(), id)
	if err != nil || session == nil {
		respondError(w, http.StatusNotFound, "session_not_found")
		return
	}

	ownerAuthorized, err := h.authorizeSessionOwner(r, session)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if !ownerAuthorized {
		respondError(w, http.StatusForbidden, "session_does_not_belong_to_you")
		return
	}

	sessionSharesKey := fmt.Sprintf("session:%s:shares", session.ID.String())
	tokens, err := h.cache.SMembers(r.Context(), sessionSharesKey)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}

	shares := make([]models.ShareInfo, 0, len(tokens))
	baseURL := publicAppBaseURL(r, h.cfg.CORSOrigin)
	for _, token := range tokens {
		si := models.ShareInfo{Token: token, ShareURL: fmt.Sprintf("%s/share/%s", baseURL, token)}
		// Attempt to get metadata
		meta, metaErr := h.cache.HGetAll(r.Context(), shareMetaKey(token))
		if metaErr == nil {
			if t, err := time.Parse(time.RFC3339, meta["created_at"]); err == nil {
				si.CreatedAt = t
			}
			if t, err := time.Parse(time.RFC3339, meta["expires_at"]); err == nil {
				si.ExpiresAt = t
			}
		}
		shares = append(shares, si)
	}

	respondJSON(w, http.StatusOK, models.ListSharesResponse{Shares: shares})
}

// RevokeShare deletes a specific share token for a session.
func (h *Handler) RevokeShare(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid_session_id")
		return
	}
	token := chi.URLParam(r, "token")
	if token == "" {
		respondError(w, http.StatusBadRequest, "missing_share_token")
		return
	}

	session, err := h.store.GetSession(r.Context(), id)
	if err != nil || session == nil {
		respondError(w, http.StatusNotFound, "session_not_found")
		return
	}

	ownerAuthorized, err := h.authorizeSessionOwner(r, session)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}
	if !ownerAuthorized {
		respondError(w, http.StatusForbidden, "session_does_not_belong_to_you")
		return
	}

	// A caller may only revoke links of the session it owns.
	if sid, err := h.cache.Get(r.Context(), shareTokenKey(token)); err == nil && sid != session.ID.String() {
		respondError(w, http.StatusNotFound, "share_invalid")
		return
	}

	// Remove share token from the cache
	h.cache.Del(r.Context(), shareTokenKey(token), shareMetaKey(token))
	sessionSharesKey := fmt.Sprintf("session:%s:shares", session.ID.String())
	h.cache.SRem(r.Context(), sessionSharesKey, token)

	respondJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}

// GetShare resolves a share token and returns view-only session info.
func (h *Handler) GetShare(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	if token == "" {
		respondError(w, http.StatusBadRequest, "missing_share_token")
		return
	}

	sessionID, err := h.cache.Get(r.Context(), shareTokenKey(token))
	if store.IsKeyNotFound(err) {
		respondError(w, http.StatusNotFound, "share_invalid")
		return
	}
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return
	}

	id, err := uuid.Parse(sessionID)
	if err != nil {
		respondError(w, http.StatusNotFound, "invalid_session")
		return
	}

	session, err := h.store.GetSession(r.Context(), id)
	if err != nil || session == nil {
		respondError(w, http.StatusNotFound, "session_not_found")
		return
	}

	if session.Status != models.SessionStatusRunning {
		respondError(w, http.StatusGone, "session_gone")
		return
	}

	// Look up transport from the cache (set at session activation time)
	transport := "isola"
	if t, err := h.cache.Get(r.Context(), fmt.Sprintf("session:%s:transport", session.ID.String())); err == nil && t != "" {
		transport = t
	}

	setSensitiveNoStore(w)
	respondJSON(w, http.StatusOK, map[string]interface{}{
		"id":           session.ID.String(),
		"target_url":   session.TargetURL,
		"vnc_password": "",
		"status":       session.Status,
		"expires_at":   session.ExpiresAt,
		"transport":    transport,
	})
}

// extractSessionToken: header only — query tokens leak through logs/history/Referer
// (the WS handshake is the one exception, handled in the ws proxy).
func extractSessionToken(r *http.Request) string {
	return strings.TrimSpace(r.Header.Get("X-Session-Token"))
}

func normalizeOrSearch(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return trimmed
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return trimmed
	}
	if strings.ContainsAny(trimmed, " \t\n\r") {
		return "https://duckduckgo.com/?q=" + url.QueryEscape(trimmed)
	}
	hostOnly := strings.SplitN(trimmed, "/", 2)[0]
	hostOnly = strings.SplitN(hostOnly, "?", 2)[0]
	hostOnly = strings.SplitN(hostOnly, "#", 2)[0]
	if strings.HasSuffix(strings.ToLower(hostOnly), "localhost") ||
		(len(hostOnly) >= 9 && strings.EqualFold(hostOnly[:9], "localhost")) ||
		strings.HasPrefix(strings.ToLower(hostOnly), "localhost:") {
		return trimmed
	}
	if net.ParseIP(hostOnly) != nil {
		return trimmed
	}
	if idx := strings.LastIndex(hostOnly, ":"); idx > 0 {
		if ip := net.ParseIP(hostOnly[:idx]); ip != nil {
			return trimmed
		}
	}
	lastDot := strings.LastIndex(hostOnly, ".")
	if lastDot > 0 && lastDot < len(hostOnly)-2 {
		tld := hostOnly[lastDot+1:]
		hasDigit := false
		for _, r := range tld {
			if r >= '0' && r <= '9' {
				hasDigit = true
				break
			}
		}
		if !hasDigit && len(tld) >= 2 {
			allLetter := true
			for _, r := range tld {
				if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
					allLetter = false
					break
				}
			}
			if allLetter {
				return trimmed
			}
		}
	}
	return "https://duckduckgo.com/?q=" + url.QueryEscape(trimmed)
}

// ValidateNavigationURL applies the session-create rules (http/https, public
// address) to a later navigation, such as an MCP navigate or a new tab.
func ValidateNavigationURL(rawURL string) error {
	_, err := validateSessionURL(rawURL)
	return err
}

// validateSessionURL checks that a URL is safe to open in a remote browser session.
func validateSessionURL(rawURL string) (*validatedSessionTarget, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid URL format")
	}
	// Only allow http and https
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("only http and https URLs are allowed")
	}
	// Reject empty host
	if parsed.Host == "" {
		return nil, fmt.Errorf("URL must include a hostname")
	}

	host := parsed.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if isInternalIP(ip) {
			return nil, fmt.Errorf("internal IP addresses are not allowed")
		}
		return &validatedSessionTarget{}, nil
	}

	addrs, err := net.LookupIP(host)
	if err != nil || len(addrs) == 0 {
		return nil, fmt.Errorf("hostname must resolve to a public IP address")
	}
	var pinnedIP string
	for _, addr := range addrs {
		if isInternalIP(addr) {
			return nil, fmt.Errorf("URL resolves to an internal IP address")
		}
		if pinnedIP == "" {
			pinnedIP = addr.String()
		}
	}
	if pinnedIP == "" {
		return nil, fmt.Errorf("hostname must resolve to a public IP address")
	}
	return &validatedSessionTarget{PinnedHost: host, PinnedIP: pinnedIP}, nil
}

// passwordAlphabet is the character set for generated secrets. Alphanumeric
// only so tokens are URL- and header-safe. A 32-character session token
// carries ~190 bits of entropy.
const passwordAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// generatePassword returns a cryptographically random string of the requested
// length drawn from passwordAlphabet (unbiased rejection sampling via rand.Int).
func generatePassword(length int) (string, error) {
	if length <= 0 {
		return "", fmt.Errorf("invalid password length %d", length)
	}
	alphabetSize := big.NewInt(int64(len(passwordAlphabet)))
	out := make([]byte, length)
	for i := range out {
		n, err := rand.Int(rand.Reader, alphabetSize)
		if err != nil {
			return "", err
		}
		out[i] = passwordAlphabet[n.Int64()]
	}
	return string(out), nil
}

type validatedSessionTarget struct {
	PinnedHost string
	PinnedIP   string
}

func controlTokenKey(sessionID string) string {
	return fmt.Sprintf("session:%s:control_token", sessionID)
}

func shareTokenKey(token string) string {
	return "share:" + token
}

func shareMetaKey(token string) string {
	return "share:" + token + ":meta"
}

func sessionSharesKey(sessionID string) string {
	return fmt.Sprintf("session:%s:shares", sessionID)
}

// sessionDuration returns the initial session lifetime. With session.timer
// set to false it is 0 (unlimited) regardless of default_min.
func (h *Handler) sessionDuration() time.Duration {
	if !h.cfg.SessionTimer {
		return 0
	}
	return time.Duration(h.cfg.SessionDefaultMin) * time.Minute
}

// provisioningTokenTTL is how long control/view tokens live: the session
// lifetime plus a provisioning buffer. Minimum 10 minutes — the token must
// survive the provisioning window.
func provisioningTokenTTL(sessionDuration time.Duration) time.Duration {
	if sessionDuration <= 0 {
		return 10 * time.Minute
	}
	return sessionDuration + 10*time.Minute
}

func applySessionTTL(ctx context.Context, cache *store.MemCache, key string, ttl time.Duration) {
	if ttl <= 0 {
		cache.Persist(ctx, key)
		return
	}
	cache.Expire(ctx, key, ttl)
}

// unlimitedShareTTL bounds share lifetime for sessions without an expiry
// (session.timer: false or default_min = 0): the share dies with its host
// session, but since that has no expiry of its own the keys need a ceiling.
const unlimitedShareTTL = 24 * time.Hour

// shareTTL is how long share keys live: the session's remaining life (floored
// at a minute), or a fixed ceiling when the session itself is unlimited.
func shareTTL(session *models.Session) time.Duration {
	if session.ExpiresAt == nil {
		return unlimitedShareTTL
	}
	remaining := time.Until(*session.ExpiresAt)
	if remaining < time.Minute {
		return time.Minute
	}
	return remaining
}

func publicAppBaseURL(r *http.Request, configuredOrigin string) string {
	configured := config.Origins(configuredOrigin)
	if len(configured) > 0 {
		if reqOrigin := requestOrigin(r); reqOrigin != "" {
			for _, origin := range configured {
				if origin == reqOrigin {
					return origin
				}
			}
		}
		return configured[0]
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s", scheme, r.Host)
}

func requestOrigin(r *http.Request) string {
	if origin := config.NormalizeOrigin(r.Header.Get("Origin")); origin != "" {
		return origin
	}
	if ref := strings.TrimSpace(r.Referer()); ref != "" {
		if u, err := url.Parse(ref); err == nil && u.Scheme != "" && u.Host != "" {
			return config.NormalizeOrigin(u.Scheme + "://" + u.Host)
		}
	}
	return ""
}

func isInternalIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

func (h *Handler) getControlToken(ctx context.Context, sessionID string) (string, error) {
	token, err := h.cache.Get(ctx, controlTokenKey(sessionID))
	if store.IsKeyNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return token, nil
}

// ensureControlToken returns a valid control token, creating one if the cache
// entry expired while the session is still running.
func (h *Handler) ensureControlToken(ctx context.Context, session *models.Session) (string, error) {
	token, err := h.getControlToken(ctx, session.ID.String())
	if err != nil {
		return "", err
	}
	if token != "" {
		return token, nil
	}
	if session.UserID != uuid.Nil || session.Status != models.SessionStatusRunning {
		return "", nil
	}
	token, err = generatePassword(32)
	if err != nil {
		return "", err
	}
	// Unlimited session: persist the token — it must remain valid for the
	// whole session, which ends only when the owner leaves (or an admin or
	// reaper finalizes it, deleting the key).
	ttl := time.Duration(0) // 0 = no expiry for Cache.Set
	if session.ExpiresAt != nil {
		ttl = time.Until(*session.ExpiresAt) + 10*time.Minute
		if ttl < 10*time.Minute {
			ttl = 10 * time.Minute
		}
	}
	if err := h.cache.Set(ctx, controlTokenKey(session.ID.String()), token, ttl); err != nil {
		return "", err
	}
	return token, nil
}

// ownedRunningSession resolves the {id} path parameter to a running session the
// caller owns. It writes the error response itself, so a handler only has to
// return when ok is false.
func (h *Handler) ownedRunningSession(w http.ResponseWriter, r *http.Request) (*models.Session, bool) {
	session, ok := h.resolveSession(w, r)
	if !ok {
		return nil, false
	}
	// Status first: a non-running session answers 404 without revealing whether
	// the caller holds its token.
	if session.Status != models.SessionStatusRunning {
		respondError(w, http.StatusNotFound, "session_not_found")
		return nil, false
	}
	if !h.authorizeOwner(w, r, session) {
		return nil, false
	}
	return session, true
}

// ownedActiveSession resolves {id} to a running session the caller owns, or
// answers for a session whose container may still be coming up: provisioning is
// 409 (retry), anything finished is 404. Ownership is proved before the 409 so a
// caller cannot probe for sessions it does not hold.
func (h *Handler) ownedActiveSession(w http.ResponseWriter, r *http.Request) (*models.Session, bool) {
	session, ok := h.resolveSession(w, r)
	if !ok {
		return nil, false
	}
	switch session.Status {
	case models.SessionStatusRunning:
		if !h.authorizeOwner(w, r, session) {
			return nil, false
		}
	case models.SessionStatusProvisioning:
		if !h.authorizeOwner(w, r, session) {
			return nil, false
		}
		respondError(w, http.StatusConflict, "container_not_ready")
		return nil, false
	default:
		respondError(w, http.StatusNotFound, "session_not_found")
		return nil, false
	}
	return session, true
}

// sessionContainerAddr returns the streamer's published address for a session
// that has one; 409 when the container is not registered yet.
func (h *Handler) sessionContainerAddr(w http.ResponseWriter, r *http.Request, session *models.Session) (string, bool) {
	addr, err := h.cache.Get(r.Context(), "session:"+session.ID.String())
	if err != nil || addr == "" {
		respondError(w, http.StatusConflict, "container_not_ready")
		return "", false
	}
	return addr, true
}

// resolveSession parses {id} and loads the row, writing the error itself.
func (h *Handler) resolveSession(w http.ResponseWriter, r *http.Request) (*models.Session, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid_session_id")
		return nil, false
	}
	session, err := h.store.GetSession(r.Context(), id)
	if err != nil || session == nil {
		respondError(w, http.StatusNotFound, "session_not_found")
		return nil, false
	}
	return session, true
}

// authorizeOwner proves the caller holds the session's control token, writing
// the error itself.
func (h *Handler) authorizeOwner(w http.ResponseWriter, r *http.Request, session *models.Session) bool {
	ownerAuthorized, err := h.authorizeSessionOwner(r, session)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "internal_error")
		return false
	}
	if !ownerAuthorized {
		respondError(w, http.StatusForbidden, "session_does_not_belong_to_you")
		return false
	}
	return true
}

func (h *Handler) authorizeSessionOwner(r *http.Request, session *models.Session) (bool, error) {
	token := extractSessionToken(r)
	if token == "" {
		return false, nil
	}

	expected, err := h.getControlToken(r.Context(), session.ID.String())
	if err != nil {
		return false, err
	}
	if expected == "" {
		return false, nil
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(expected)) != 1 {
		return false, nil
	}
	// Any authenticated owner call is activity: an API client polling /network
	// or /intel must not be idle-reaped at five minutes just because it never
	// opened a viewer WebSocket.
	_ = h.store.UpdateLastActivity(r.Context(), session.ID)
	return true, nil
}

func respondJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("encode error: %v", err)
	}
}

func setSensitiveNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

// maxJSONBodyBytes: generous vs the few-KiB create payload, bounds unauthenticated buffering.
const maxJSONBodyBytes = 64 << 10

// errBodyTooLarge marks a decode that hit maxJSONBodyBytes, so callers can tell
// an oversized body apart from malformed JSON.
var errBodyTooLarge = errors.New("request body too large")

// decodeJSON decodes r.Body into dst with a size cap and permissive fields.
func decodeJSON(r *http.Request, dst interface{}) error {
	return decodeJSONBody(r, dst, false)
}

// decodeJSONBody is the single body cap and size-error mapping both decoders
// share. strict rejects unknown fields so a typo like "httpOnly" cannot
// silently drop an attribute the caller believed was set.
func decodeJSONBody(r *http.Request, dst interface{}, strict bool) error {
	// A nil ResponseWriter is passed to http.MaxBytesReader deliberately: the
	// caller decides the response, so an oversized body keeps a stable error
	// code instead of Go's implicit 413.
	body := http.MaxBytesReader(nil, r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(body)
	if strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return errBodyTooLarge
		}
		return err
	}
	// Strict callers get exactly one JSON value: a second object after the
	// first is a client bug, and silently ignoring it hides half the payload.
	if strict && dec.More() {
		return errors.New("unexpected data after the JSON body")
	}
	return nil
}

// respondDecodeError maps a decodeJSON failure onto the API error contract.
func respondDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, errBodyTooLarge) {
		respondError(w, http.StatusRequestEntityTooLarge, "payload_too_large")
		return
	}
	respondError(w, http.StatusBadRequest, "invalid_request_body")
}

func respondError(w http.ResponseWriter, status int, code string) {
	respondErrorMessage(w, status, code, errorMessageForCode(code))
}

// respondErrorMessage is respondError for a code whose message must carry detail
// the code cannot express (a validation reason, a guard's own text). The code
// stays a stable snake_case token clients match on; only the message varies.
func respondErrorMessage(w http.ResponseWriter, status int, code, message string) {
	respondJSON(w, status, models.ErrorResponse{
		Error: models.APIError{
			Code:    code,
			Message: message,
		},
	})
}

// errorMessageForCode returns a human-readable message for an error code.
// Falls back to the code itself if no mapping exists.
func errorMessageForCode(code string) string {
	switch code {
	case "internal_error":
		return "An internal error occurred"
	case "screenshot_failed":
		return "The sandbox could not take the picture. Try again; a session on an older sandbox image cannot take one"
	case "invalid_session_id":
		return "Invalid session ID format"
	case "session_not_found":
		return "Session not found"
	case "invalid_request_body":
		return "Invalid request body"
	case "payload_too_large":
		return "Request body exceeds the maximum allowed size"
	case "missing_authorization":
		return "Missing authorization header"
	case "invalid_token":
		return "Invalid or expired token"
	case "session_does_not_belong_to_you":
		return "Session does not belong to you"
	case "failed_to_generate_share_token":
		return "Failed to generate share token"
	case "handover_closed":
		return "This handover is finished or the link is invalid"
	case "invalid_handover_key":
		return "X-Handover-Key must be 32 hexadecimal characters"
	case "handover_claimed":
		return "This link is already open in another browser"
	case "mcp_disabled":
		return "Agents cannot join because MCP is off on this server"
	case "agent_connected":
		return "An agent is already in this session"
	case "no_agent":
		return "There is no agent in this session"
	case "invalid_handover_status":
		return "Status must be done or failed"
	case "missing_share_token":
		return "Missing share token parameter"
	case "url_is_required":
		return "URL is required"
	case "unsupported_browser_type":
		return "Unsupported or disabled browser type"
	case "too_many_requests":
		return "Too many requests"
	case "max_sessions_reached":
		return "Maximum concurrent sessions reached"
	case "unauthorized":
		return "Unauthorized"
	case "forbidden":
		return "Forbidden"
	case "invalid_url":
		return "The requested URL is not allowed"
	case "invalid_resolution":
		return "Resolution is invalid or exceeds the session's launch resolution"
	case "invalid_tor_country":
		return "Tor exit country is invalid"
	case "invalid_timezone":
		return "Timezone is invalid"
	case "invalid_locale":
		return "Locale is invalid"
	case "invalid_mode":
		return "Mode must be hostile or restricted"
	case "invalid_allowed_sites":
		return "The list of allowed sites is invalid"
	case "url_outside_allowed_sites":
		return "The URL is not on one of the session's allowed sites"
	case "invalid_browser_theme":
		return "Browser theme must be dark, light or auto"
	case "invalid_frame_rate":
		return "Frame rate must be between 0 and 120"
	case "invalid_bandwidth":
		return "Bandwidth must be zero (automatic) or a positive number of kbps"
	case "session_unlimited":
		return "Session is unlimited — nothing to extend"
	case "extend_failed":
		return "Failed to extend session"
	case "resize_failed":
		return "Failed to resize session"
	case "container_not_ready":
		return "Session container is not ready"
	case "graph_render_failed":
		return "Failed to render the resource graph"
	case "graph_render_busy":
		return "A resource graph render is already running for this session"
	case "invalid_intel_query":
		return "Invalid intelligence query"
	case "intel_failed":
		return "Failed to reach the session's intelligence endpoint"
	case "intel_disabled":
		return "Recon is disabled by the operator"
	case "graph_render_timeout":
		return "Resource graph render timed out"
	case "invalid_graph_options":
		return "Invalid resource graph options"
	case "invalid_network_query":
		return "Invalid network log query"
	case "network_failed":
		return "Failed to read the session's network log"
	case "audio_toggle_failed":
		return "Failed to toggle audio"
	case "invalid_seed":
		return "Invalid custom session data"
	case "seed_origin_mismatch":
		return "The page is not on the origin this data targets — navigate first"
	case "seed_unavailable":
		return "The session's page is not reachable right now"
	case "seed_failed":
		return "Failed to apply custom session data"
	case "seed_timeout":
		return "Applying custom data to the page timed out"
	case "audio_unsupported":
		return "Audio toggle is only supported for isola sessions"
	case "share_invalid":
		return "Share link expired or invalid"
	case "invalid_session":
		return "Invalid session"
	case "session_gone":
		return "Session no longer active"
	case "session_not_running":
		return "Session is not running"
	case "capture_disabled":
		return "Resource capture is disabled"
	case "capture_not_recording":
		return "No resource capture is recording for this session"
	case "capture_failed":
		return "Resource capture failed"
	case "capture_already_recording":
		return "A resource capture is already starting for this session"
	case "archive_exists":
		return "An archive already exists for this session"
	case "capture_quota_exceeded":
		return "Resource capture quota exceeded"
	case "archive_not_found":
		return "Resource archive not found"
	case "archive_key_invalid":
		return "Invalid or missing archive key"
	case "blob_not_found":
		return "Resource blob not found"
	case "invalid_path":
		return "Invalid archive file path"
	default:
		return code
	}
}

// authorizedForSessionCreate gates container spawn when api.token is configured.
func (h *Handler) authorizedForSessionCreate(r *http.Request) error {
	if len(h.cfg.APITokens) == 0 {
		return nil
	}
	// In-process callers (MCP) bypass the REST bearer gate via a context marker, never an HTTP header.
	if internal, _ := r.Context().Value(internalCreateKey{}).(bool); internal {
		return nil
	}
	if isomw.CheckBearerAny(r, h.cfg.APITokens) {
		return nil
	}
	return errors.New("unauthorized")
}

// internalCreateKey is the context key for WithInternalSessionCreate.
type internalCreateKey struct{}

// WithInternalSessionCreate marks ctx as belonging to an in-process caller that
// has already been authenticated (MCP). Only the MCP server should use it.
func WithInternalSessionCreate(ctx context.Context) context.Context {
	return context.WithValue(ctx, internalCreateKey{}, true)
}

// pluginConfig delegates to the extension point if set, otherwise returns nil.
func (h *Handler) pluginConfig() []map[string]interface{} {
	if h.ext != nil && h.ext.PluginConfig != nil {
		return h.ext.PluginConfig()
	}
	return nil
}

func getViewerCount(ctx context.Context, cache *store.MemCache, sessionID string) int {
	val, err := store.GetInt(cache, ctx, fmt.Sprintf("viewer_count:%s", sessionID))
	if err != nil {
		return 0
	}
	return val
}
