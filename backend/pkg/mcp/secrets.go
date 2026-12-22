package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog/log"

	"github.com/dm0xa/isola-browser/backend/pkg/config"
	"github.com/dm0xa/isola-browser/backend/pkg/models"
)

// An agent uses a password by name: it types {{shop_password}} and isola fills
// the value, in the sandbox, only on the secret's own sites and only into a
// password field. The value is masked in every tool answer.

var secretRefPattern = regexp.MustCompile(`^\{\{\s*([A-Za-z0-9_-]{1,64})\s*\}\}$`)

// secretFor resolves text that is exactly {{name}}. With no secrets configured
// such text is only text.
func (s *Service) secretFor(text string) (*config.NamedSecret, error) {
	if s.deps.Cfg == nil || len(s.deps.Cfg.Secrets) == 0 {
		return nil, nil
	}
	m := secretRefPattern.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		for _, sec := range s.deps.Cfg.Secrets {
			if strings.Contains(text, "{{"+sec.Name+"}}") {
				return nil, fmt.Errorf("{{%s}} must be the whole value, not part of a longer text", sec.Name)
			}
		}
		return nil, nil
	}
	for i := range s.deps.Cfg.Secrets {
		if s.deps.Cfg.Secrets[i].Name == m[1] {
			return &s.deps.Cfg.Secrets[i], nil
		}
	}
	return nil, fmt.Errorf("no secret is named %q", m[1])
}

func (s *Service) fillSecret(ctx context.Context, sess *models.Session, ref string, sec *config.NamedSecret) error {
	if ref == "" {
		return fmt.Errorf("a secret needs the ref of a password field")
	}
	if err := requireLimits(sess, "a secret"); err != nil {
		return err
	}
	sid := sess.ID.String()
	_, status, err := s.streamerPOST(ctx, sid, "/secret", map[string]any{"ref": ref, "value": sec.Value, "sites": sec.Sites})
	log.Info().Str("event_type", "mcp.secret_used").Str("secret", sec.Name).Str("session_id", sid).
		Str("caller", callerFromContext(ctx)).Bool("filled", err == nil).Msg("audit: named secret")
	return needsNewerImage(err, status, "a secret")
}

// usableSecrets lists the secrets a restricted session limited to sites could
// use, by name.
func (s *Service) usableSecrets(mode string, sites []string) []map[string]any {
	if s.deps.Cfg == nil || mode != config.ModeRestricted || len(sites) == 0 {
		return nil
	}
	var out []map[string]any
	for _, sec := range s.deps.Cfg.Secrets {
		if sitesOverlap(sec.Sites, sites) {
			out = append(out, map[string]any{"use": "{{" + sec.Name + "}}", "sites": sec.Sites})
		}
	}
	return out
}

// sitesOverlap: either list may name a parent of an entry in the other.
func sitesOverlap(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if config.SiteAllowed([]string{x}, "https://"+y) || config.SiteAllowed([]string{y}, "https://"+x) {
				return true
			}
		}
	}
	return false
}

// secretMasker replaces secret values in tool answers, in the forms text can
// carry them: as is, escaped in JSON or a quoted string, and encoded in a URL.
func secretMasker(secrets []config.NamedSecret) func(string) string {
	forms := map[string]string{}
	for _, sec := range secrets {
		mask := "{{" + sec.Name + "}}"
		inJSON, _ := json.Marshal(sec.Value)
		for _, form := range []string{
			sec.Value, url.QueryEscape(sec.Value), url.PathEscape(sec.Value),
			unquote(string(inJSON)), unquote(strconv.Quote(sec.Value)),
		} {
			forms[form] = mask
		}
	}
	keys := make([]string, 0, len(forms))
	for k := range forms {
		keys = append(keys, k)
	}
	// Longest first, so that a secret containing another is masked whole.
	sort.Slice(keys, func(i, j int) bool {
		return len(keys[i]) > len(keys[j]) || len(keys[i]) == len(keys[j]) && keys[i] < keys[j]
	})
	pairs := make([]string, 0, 2*len(keys))
	for _, k := range keys {
		pairs = append(pairs, k, forms[k])
	}
	return strings.NewReplacer(pairs...).Replace
}

func unquote(s string) string { return s[1 : len(s)-1] }

func maskMiddleware(secrets []config.NamedSecret) mcp.Middleware {
	mask := secretMasker(secrets)
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if r, ok := res.(*mcp.CallToolResult); ok && r != nil {
				for _, c := range r.Content {
					if t, ok := c.(*mcp.TextContent); ok {
						t.Text = mask(t.Text)
					}
				}
			}
			return res, err
		}
	}
}
