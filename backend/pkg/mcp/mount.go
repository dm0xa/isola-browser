package mcp

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog/log"

	"github.com/dm0xa/isola-browser/backend/pkg/api"
	"github.com/dm0xa/isola-browser/backend/pkg/config"
	isomw "github.com/dm0xa/isola-browser/backend/pkg/middleware"
	"github.com/dm0xa/isola-browser/backend/pkg/version"
)

// clientAddrKey carries the real peer address of the /mcp request into tool
// handlers. The SDK forwards the request context to them, so an in-process call
// to the API handler keeps the caller's identity — the rate-limit guard keys on
// RemoteAddr, and httptest's placeholder would put every MCP client in one
// bucket.
type clientAddrKey struct{}

// publicURLKey carries a func(path string) string that turns a UI path into the
// address a person can open.
type publicURLKey struct{}

func clientAddrFromContext(ctx context.Context) string {
	addr, _ := ctx.Value(clientAddrKey{}).(string)
	return addr
}

// Mount registers the Streamable HTTP MCP endpoint when enabled in config.
func Mount(r chi.Router, cfg *config.Config, deps Deps) {
	if cfg == nil || !cfg.MCPEnabled {
		return
	}
	if len(cfg.MCPTokens) == 0 {
		log.Error().Msg("mcp: no token, not mounted")
		return
	}
	expectedTokens := cfg.MCPTokens

	svc := &Service{deps: deps}
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "isola",
		Version: version.String(),
	}, &mcp.ServerOptions{Instructions: serverInstructions})
	registerTools(server, svc)
	addMiddleware(server, svc, cfg)

	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return server
	}, nil)

	r.Handle("/mcp", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !isomw.CheckBearerAny(req, expectedTokens) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		// The HTTP server's 15 s write deadline is sized for REST calls. A tool
		// call legitimately waits for a container (create_session ≈ 30–120 s
		// with Tor), and exceeding the deadline closed the connection after the
		// handler had produced a response: the client saw an empty reply
		// instead of the tool result or its error.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(mcpMaxCallDuration))
		ctx := context.WithValue(req.Context(), clientAddrKey{}, req.RemoteAddr)
		ctx = context.WithValue(ctx, publicURLKey{}, func(path string) string {
			return api.PublicURL(req, cfg.CORSOrigin, path)
		})
		token := strings.TrimSpace(strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "))
		ctx = context.WithValue(ctx, callerKey{}, tokenFingerprint(token))
		mcpHandler.ServeHTTP(w, req.WithContext(ctx))
	}))
	log.Info().Msg("mcp: mounted")
}

func addMiddleware(server *mcp.Server, svc *Service, cfg *config.Config) {
	server.AddReceivingMiddleware(svc.guestMiddleware)
	// The last one added runs outermost. Masking goes inside the audit, which
	// logs a failed call's message.
	if len(cfg.Secrets) > 0 {
		server.AddReceivingMiddleware(maskMiddleware(cfg.Secrets))
	}
	server.AddReceivingMiddleware(auditMiddleware)
}

// mcpMaxCallDuration bounds one MCP HTTP response. It covers the slowest tool
// (create_session's stream-ready wait plus the document wait) with headroom.
const mcpMaxCallDuration = 3 * time.Minute
