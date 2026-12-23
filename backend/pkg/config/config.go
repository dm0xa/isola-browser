package config

import (
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	// Embedded tz database: a zone the session will use must validate on a
	// host whose image has no tzdata (a scratch container, a minimal CI runner).
	_ "time/tzdata"

	"gopkg.in/yaml.v3"

	"github.com/dm0xa/isola-browser/backend/pkg/capture"
)

// isolaEnvPrefix: ISOLA_<NAME> first, then the legacy unprefixed <NAME>.
const isolaEnvPrefix = "ISOLA_"

// getenv resolves an isola environment variable, preferring the ISOLA_-prefixed
// name over the legacy unprefixed one.
func getenv(name string) string {
	if v := os.Getenv(isolaEnvPrefix + name); v != "" {
		return v
	}
	return os.Getenv(name)
}

// DefaultBrowserImage is the session browser image built by the Compose stack.
// A pull-based install overrides it via ISOLA_BROWSER_IMAGE to point at a
// published image instead of building locally.
const DefaultBrowserImage = "isola-browser:electron"

// SessionImage returns the Docker image for session containers: the configured
// override when set, otherwise DefaultBrowserImage. All sessions use the
// Electron offscreen image (Isola transport).
func (c *Config) SessionImage() string {
	if c != nil && c.BrowserImage != "" {
		return c.BrowserImage
	}
	return DefaultBrowserImage
}

// Origins: normalized scheme://host list, comma/space separated; invalid or "*" entries dropped.
func Origins(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t'
	})
	if len(parts) == 0 {
		return nil
	}
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		origin := NormalizeOrigin(part)
		if origin == "" || origin == "*" {
			continue
		}
		if _, ok := seen[origin]; ok {
			continue
		}
		seen[origin] = struct{}{}
		out = append(out, origin)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// NormalizeOrigin: reduce to scheme://host, "" when not a valid absolute origin.
func NormalizeOrigin(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// unusableCORSOrigin is a syntactically valid origin under the reserved .invalid
// TLD (RFC 2606) that no browser page can ever present as its Origin.
const unusableCORSOrigin = "https://cors.invalid"

// maxTorExitCountries bounds a tor exit-country list. Tor's own limit is far
// higher; this only rejects absurd input before it reaches a container.
const maxTorExitCountries = 10

// NetworkLogMaxEntriesDefault: mirrored independently in isola-streamer/netlog.go.
const NetworkLogMaxEntriesDefault = 1000

// NetworkLogMaxEntriesMax bounds a configured window. Entries are metadata
// only, so a high cap is cheap, but an unbounded value would still let one
// long-lived session pin arbitrarily much memory.
const NetworkLogMaxEntriesMax = 10000

// NormalizeTorCountry: lowercase, de-duplicated ISO alpha-2 list; empty = any exit.
func NormalizeTorCountry(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	codes := make([]string, 0, 4)
	seen := make(map[string]bool, 4)
	for _, part := range strings.Split(raw, ",") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		code := strings.ToLower(trimmed)
		if len(code) != 2 || code[0] < 'a' || code[0] > 'z' || code[1] < 'a' || code[1] > 'z' {
			return "", fmt.Errorf("invalid country code %q (want an ISO 3166-1 alpha-2 code, e.g. se)", trimmed)
		}
		if seen[code] {
			continue
		}
		seen[code] = true
		codes = append(codes, code)
	}
	if len(codes) == 0 {
		return "", nil
	}
	if len(codes) > maxTorExitCountries {
		return "", fmt.Errorf("too many country codes (max %d)", maxTorExitCountries)
	}
	return strings.Join(codes, ","), nil
}

// localePattern is the accepted BCP-47 shape for a session locale: a 2-3 letter
// language subtag followed by 2-8 alphanumeric subtags (script, region,
// variants). Anything else is a client error rather than a silent fallback.
var localePattern = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)

// NormalizeTimezone canonicalizes an IANA zone name and rejects anything
// time.LoadLocation cannot resolve: the page-visible zone comes from
// Emulation.setTimezoneOverride, so an unusable name would leave the session on
// UTC while claiming otherwise. Empty means unset (the image default, UTC).
// "Local" names the backend host's own zone and has no meaning in a sandbox.
func NormalizeTimezone(raw string) (string, error) {
	zone := strings.TrimSpace(raw)
	if zone == "" {
		return "", nil
	}
	if strings.EqualFold(zone, "Local") {
		return "", fmt.Errorf("invalid timezone %q (want an IANA zone, e.g. Europe/Stockholm)", zone)
	}
	// time.LoadLocation matches case-sensitively on a case-sensitive
	// filesystem, so resolve the registered spelling first. It is also the
	// spelling Chromium's ICU requires ("europe/stockholm" is not
	// "Europe/Stockholm").
	if canonical, ok := canonicalZoneName(zone); ok {
		zone = canonical
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return "", fmt.Errorf("unknown timezone %q (want an IANA zone, e.g. Europe/Stockholm)", zone)
	}
	return loc.String(), nil
}

// zoneinfoRoots are the directories tzdata is read from on the supported hosts
// (macOS and the Debian backend image).
var zoneinfoRoots = []string{
	"/usr/share/zoneinfo",
	"/usr/lib/zoneinfo",
	"/usr/share/lib/zoneinfo",
	"/usr/lib/locale/TZ",
	"/etc/zoneinfo",
}

// canonicalZoneName restores the registered spelling of a zone by walking the
// zoneinfo trees entry by entry, which is the only case-insensitive match Go
// offers (`time.LoadLocation` is case-sensitive on Linux). The on-disk names
// are compared individually because macOS's default filesystem would accept a
// wrong-case stat. The second result is false when no tree is readable; the
// caller then validates the name unchanged against the embedded tz database.
func canonicalZoneName(zone string) (string, bool) {
	for _, root := range zoneinfoRoots {
		if canonical, ok := matchZoneName(root, zone); ok {
			return canonical, true
		}
	}
	return "", false
}

// matchZoneName walks root one path segment at a time, matching each segment
// case-insensitively, and returns the spelling found on disk.
func matchZoneName(root, zone string) (string, bool) {
	dir := root
	parts := strings.Split(zone, "/")
	for i, part := range parts {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "", false
		}
		name := ""
		for _, entry := range entries {
			if strings.EqualFold(entry.Name(), part) {
				name = entry.Name()
				break
			}
		}
		if name == "" {
			return "", false
		}
		dir = filepath.Join(dir, name)
		if i == len(parts)-1 {
			return strings.TrimPrefix(dir, root+string(filepath.Separator)), true
		}
	}
	return "", false
}

// NormalizeLocale validates a BCP-47 tag and fixes the conventional casing
// (language lowercase, script titlecase, region uppercase) so the value the
// streamer derives navigator.languages and Accept-Language from is stable.
// Empty means unset (the image default, en-US).
func NormalizeLocale(raw string) (string, error) {
	tag := strings.TrimSpace(raw)
	if tag == "" {
		return "", nil
	}
	if !localePattern.MatchString(tag) {
		return "", fmt.Errorf("invalid locale %q (want a BCP-47 tag, e.g. sv-SE)", tag)
	}
	parts := strings.Split(tag, "-")
	parts[0] = strings.ToLower(parts[0])
	for i := 1; i < len(parts); i++ {
		switch {
		case len(parts[i]) == 2 && isAlpha(parts[i]):
			parts[i] = strings.ToUpper(parts[i])
		case len(parts[i]) == 4 && isAlpha(parts[i]):
			parts[i] = strings.ToUpper(parts[i][:1]) + strings.ToLower(parts[i][1:])
		}
	}
	return strings.Join(parts, "-"), nil
}

// isAlpha reports whether every byte is an ASCII letter.
func isAlpha(s string) bool {
	for i := range len(s) {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return len(s) > 0
}

// CORSOrigins never returns empty: chi-cors would read that as allow-all with credentials.
func (c *Config) CORSOrigins() []string {
	if c == nil {
		return []string{unusableCORSOrigin}
	}
	if origins := Origins(c.CORSOrigin); len(origins) > 0 {
		return origins
	}
	return []string{unusableCORSOrigin}
}

// BrowserEntry holds per-browser configuration.
type BrowserEntry struct {
	Enabled bool   `yaml:"enabled"`
	Flags   string `yaml:"flags"`
}

// OptionEntry holds a single option with value and label.
type OptionEntry struct {
	Value string `yaml:"value"`
	Label string `yaml:"label"`
}

// Config holds all configuration for the backend service.
type Config struct {
	Port string `yaml:"-"`
	// Optional external stores; this build keeps sessions in memory.
	DatabaseURL string `yaml:"-"`
	RedisURL    string `yaml:"-"`
	DockerHost  string `yaml:"-"`
	// plain: IPs to --dns. tls/https: local forwarder on browser-net; entries may be IPs, hostnames or URLs.
	DNSServers []string `yaml:"-"`
	DNSMode    string   `yaml:"-"` // plain | tls | https
	// Tor exit pin (ISO alpha-2 list); empty = any exit. See NormalizeTorCountry.
	TorExitCountry string `yaml:"-"`
	CORSOrigin     string `yaml:"-"`
	// SessionTimezone / SessionLocale are the deployment-wide page identity
	// defaults, applied when a session request does not name its own. Empty
	// keeps the sandbox's own UTC / en-US.
	SessionTimezone   string `yaml:"-"`
	SessionLocale     string `yaml:"-"`
	JWTSecret         string `yaml:"-"`
	SessionDefaultMin int    `yaml:"-"` // default session duration in minutes
	SessionMaxMin     int    `yaml:"-"` // maximum session duration in minutes
	SessionExtendMin  int    `yaml:"-"` // minutes added per extend action
	SessionTimer      bool   `yaml:"-"` // when false: sessions are unlimited and close when the owner leaves the page
	InactivityMin     int    `yaml:"-"` // minutes of inactivity before auto-termination
	// MaxSessions caps provisioning+running sessions; 0 = unlimited. Container RAM is the cost.
	MaxSessions int `yaml:"-"`
	// NetworkLogMaxEntries: capture window shared by the streamer, viewer and MCP. Metadata only.
	NetworkLogMaxEntries int `yaml:"-"`
	// IntelEnabled gates /intel and its MCP tools, for purely passive deployments.
	IntelEnabled bool `yaml:"-"`
	// IntelCAPEM is an operator-supplied CA bundle (PEM) added to the sandbox's
	// trust store for recon. Needed on TLS-inspecting networks; verification
	// is never disabled.
	IntelCAPEM string `yaml:"-"`
	// SessionCAPEM is an operator-supplied CA bundle (PEM) the sandbox browser
	// trusts on top of the public roots. Needed where TLS is inspected, so that
	// restricted sessions can open pages.
	SessionCAPEM         string                  `yaml:"-"`
	Resolution           string                  `yaml:"-"`
	ResolutionMax        string                  `yaml:"-"` // hard cap for requested resolutions (WxH)
	WarmPoolEnabled      bool                    `yaml:"-"` // keep pre-started containers so sessions start instantly
	WarmPoolSize         int                     `yaml:"-"` // number of containers kept warm when enabled
	WarmPoolTorSize      int                     `yaml:"-"` // Tor-baked warm containers (Tor cannot be enabled after boot)
	BrowserType          string                  `yaml:"-"` // default browser type
	BrowserTheme         string                  `yaml:"-"`
	BrowserImage         string                  `yaml:"-"` // session container image; empty = DefaultBrowserImage
	Browsers             map[string]BrowserEntry `yaml:"-"` // per-browser config (keyed by type: chromium)
	AuthEnabled          bool                    `yaml:"-"`
	ResolutionVisible    bool                    `yaml:"-"`
	Resolutions          []OptionEntry           `yaml:"-"`
	BrowserVisible       bool                    `yaml:"-"`
	BrowserOptions       []OptionEntry           `yaml:"-"`
	TransportVisible     bool                    `yaml:"-"`
	TransportOptions     []OptionEntry           `yaml:"-"`
	DefaultTransport     string                  `yaml:"-"`
	IsolaTabs            *bool                   `yaml:"-"` // tab strip + address bar for isola transport (nil = enabled)
	DisableURLValidation bool                    `yaml:"-"`
	LogLevel             string                  `yaml:"-"`
	RateLimitingEnabled  bool                    `yaml:"-"`
	MCPEnabled           bool                    `yaml:"-"`
	// MCPTokens are accepted Bearer secrets for POST /mcp. Empty means MCP
	// cannot be enabled.
	MCPTokens []string `yaml:"-"`
	// Secrets are passwords MCP agents may use by name.
	Secrets []NamedSecret `yaml:"-"`
	// APITokens optionally gate POST /api/sessions (container spawn). Empty =
	// anonymous creation allowed (default).
	APITokens []string `yaml:"-"`

	// ModulesDir is the root for out-of-process plugin modules (one package
	// subdirectory each). Empty (default) runs with no modules, no sockets and
	// no child processes. Env only: ISOLA_MODULES_DIR.
	ModulesDir string `yaml:"-"`

	// Capture is the resource-capture configuration (host-side archives of
	// downloaded bodies). The manager is only built when Capture.Enabled.
	Capture capture.Config `yaml:"-"`

	// Extension fields: round-trip storage only; absent from YAML/env and /api/config.
	InstalledModules         map[string]string `json:"installed_modules,omitempty"`
	LicenseServerURL         string            `json:"license_server_url,omitempty"`
	NetworkMonitoringEnabled bool              `json:"network_monitoring_enabled,omitempty"`
	SIEMWebhookURL           string            `json:"siem_webhook_url,omitempty"`
	DLPClipboardMode         string            `json:"dlp_clipboard_mode,omitempty"` // "" | "block_out" | "block_in" | "block_all"
}

// IsBrowserEnabled returns whether a given browser type is enabled.
func (c *Config) IsBrowserEnabled(browserType string) bool {
	entry, ok := c.Browsers[browserType]
	return ok && entry.Enabled
}

// BrowserFlagsFor returns the flags for the given browser type.
func (c *Config) BrowserFlagsFor(browserType string) string {
	if entry, ok := c.Browsers[browserType]; ok {
		return entry.Flags
	}
	return ""
}

// ClampResolution fits "WxH" inside the max box, aspect preserved (the viewer maps
// coordinates 1:1); unparsable input is returned unchanged.
func (c *Config) ClampResolution(resolution string) string {
	maxW, maxH := 0, 0
	if _, err := fmt.Sscanf(c.ResolutionMax, "%dx%d", &maxW, &maxH); err != nil || maxW <= 0 || maxH <= 0 {
		return resolution
	}
	w, h := 0, 0
	if _, err := fmt.Sscanf(resolution, "%dx%d", &w, &h); err != nil || w <= 0 || h <= 0 {
		// Unparsable or out-of-range (e.g. an integer that overflows int):
		// fail closed to the configured default instead of passing the raw
		// client string through, which would bypass the framebuffer cap.
		return c.Resolution
	}
	if w <= maxW && h <= maxH {
		return resolution
	}
	scale := math.Min(float64(maxW)/float64(w), float64(maxH)/float64(h))
	scaledW := int(float64(w) * scale)
	scaledH := int(float64(h) * scale)
	if scaledW < 2 {
		scaledW = 2
	}
	if scaledH < 2 {
		scaledH = 2
	}
	return fmt.Sprintf("%dx%d", scaledW, scaledH)
}

type configFile struct {
	Server struct {
		Port string `yaml:"port"`
	} `yaml:"server"`
	Database struct {
		URL string `yaml:"url"`
	} `yaml:"database"`
	Redis struct {
		URL string `yaml:"url"`
	} `yaml:"redis"`
	Docker struct {
		Host string `yaml:"host"`
	} `yaml:"docker"`
	DNS struct {
		Mode    string   `yaml:"mode"`
		Servers []string `yaml:"servers"`
	} `yaml:"dns"`
	Tor struct {
		// ExitCountry pins Tor exits for tor_enabled sessions (ISO 3166-1
		// alpha-2 codes, comma-separated). Empty = any exit.
		ExitCountry string `yaml:"exit_country"`
	} `yaml:"tor"`
	CORS struct {
		Origin string `yaml:"origin"`
	} `yaml:"cors"`
	Session struct {
		DefaultMin    int    `yaml:"default_min"`
		MaxMin        int    `yaml:"max_min"`
		ExtendMin     int    `yaml:"extend_min"`
		Timer         bool   `yaml:"timer"` // false = no countdown; sandbox closes when the owner leaves the page
		InactivityMin int    `yaml:"inactivity_min"`
		Resolution    string `yaml:"resolution"`
		MaxResolution string `yaml:"max_resolution"` // hard cap applied to every requested resolution
		// NetworkLogMaxEntries is the number of network requests a session's
		// capture window retains (default 1000).
		NetworkLogMaxEntries int `yaml:"network_log_max_entries"`
		// Timezone / Locale are the page-visible identity defaults (IANA zone,
		// BCP-47 tag). Empty = the image's UTC / en-US.
		Timezone string `yaml:"timezone"`
		Locale   string `yaml:"locale"`
		// CAFile is a PEM bundle the sandbox browser trusts as well.
		CAFile string `yaml:"ca_file"`
	} `yaml:"session"`
	WarmPool struct {
		Enabled bool `yaml:"enabled"`
		Size    int  `yaml:"size"`
		// TorSize is the number of Tor-baked warm containers. Pointer so an
		// explicit `tor_size: 0` (never pre-warm Tor) is distinguishable from
		// "unset" (one, because a Tor cold start pays the circuit gate).
		TorSize *int `yaml:"tor_size"`
	} `yaml:"warm_pool"`
	Browser struct {
		Type     string       `yaml:"type"`
		Theme    string       `yaml:"theme"`
		Image    string       `yaml:"image"`
		Chromium BrowserEntry `yaml:"chromium"`
	} `yaml:"browser"`
	Settings struct {
		ResolutionVisible bool          `yaml:"resolution_visible"`
		Resolutions       []OptionEntry `yaml:"resolutions"`
		BrowserVisible    bool          `yaml:"browser_visible"`
		Browsers          []OptionEntry `yaml:"browsers"`
		TransportVisible  bool          `yaml:"transport_visible"`
		Transports        []OptionEntry `yaml:"transports"`
		DefaultTransport  string        `yaml:"default_transport"`
		// IsolaTabs toggles the in-viewer tab strip + address bar for the
		// isola transport. Nil (unset) defaults to enabled.
		IsolaTabs *bool `yaml:"isola_tabs"`
	} `yaml:"settings"`
	Logging struct {
		Level string `yaml:"level"`
	} `yaml:"logging"`
	Modules struct {
		RateLimiting bool `yaml:"rate_limiting"`
	} `yaml:"modules"`
	MCP struct {
		Enabled bool          `yaml:"enabled"`
		Token   TokenList     `yaml:"token"`
		Secrets []NamedSecret `yaml:"secrets"`
	} `yaml:"mcp"`
	Intel struct {
		// Enabled gates the on-demand recon endpoint. Defaults to true; probes
		// are only ever run when a caller asks for a specific host.
		Enabled bool `yaml:"enabled"`
		// CAFile is a PEM bundle added to the trust store recon uses. Point it
		// at a corporate proxy's root CA on a TLS-inspecting network.
		CAFile string `yaml:"ca_file"`
	} `yaml:"intel"`
	API struct {
		Token TokenList `yaml:"token"`
	} `yaml:"api"`
	Capture captureFile `yaml:"capture"`
}

// captureFile is the YAML shape of the capture block.
type captureFile struct {
	Enabled         bool   `yaml:"enabled"`
	Dir             string `yaml:"dir"` // empty = <ISOLA_DATA_DIR>/captures
	MaxFileBytes    int64  `yaml:"max_file_bytes"`
	MaxRecordBytes  int64  `yaml:"max_record_bytes"`
	TotalQuotaBytes int64  `yaml:"total_quota_bytes"`
	RetentionDays   int    `yaml:"retention_days"`
}

// loadCaptureConfig layers env overrides over the YAML block and resolves the
// default archive directory under the same root the session snapshot uses.
func loadCaptureConfig(file captureFile) capture.Config {
	retentionDays := envOrDefaultInt("CAPTURE_RETENTION_DAYS", file.RetentionDays)
	if retentionDays < 0 {
		retentionDays = 0
	}
	dir := strings.TrimSpace(envOrDefault("CAPTURE_DIR", file.Dir))
	if dir == "" {
		dir = filepath.Join(defaultDataDir(), "captures")
	}
	return capture.Config{
		Enabled:         envOrDefaultBool("CAPTURE_ENABLED", file.Enabled),
		Dir:             dir,
		MaxFileBytes:    envOrDefaultInt64("CAPTURE_MAX_FILE_BYTES", file.MaxFileBytes),
		MaxRecordBytes:  envOrDefaultInt64("CAPTURE_MAX_RECORD_BYTES", file.MaxRecordBytes),
		TotalQuotaBytes: envOrDefaultInt64("CAPTURE_TOTAL_QUOTA_BYTES", file.TotalQuotaBytes),
		Retention:       time.Duration(retentionDays) * 24 * time.Hour,
	}
}

// defaultDataDir mirrors cmd/single-user's ISOLA_DATA_DIR resolution: the
// sessions snapshot and capture archives live under the same root.
func defaultDataDir() string {
	if v := os.Getenv(isolaEnvPrefix + "DATA_DIR"); v != "" {
		return v
	}
	return "/var/lib/isola"
}

// TokenList is one or more secrets. YAML may be a scalar (optionally
// comma-separated) or a sequence of scalars.
type TokenList []string

func (t *TokenList) UnmarshalYAML(value *yaml.Node) error {
	if value == nil {
		*t = nil
		return nil
	}
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag == "!!null" || value.Value == "" {
			*t = nil
			return nil
		}
		*t = splitCSV(value.Value)
		return nil
	case yaml.SequenceNode:
		var out []string
		for _, n := range value.Content {
			if n == nil {
				continue
			}
			if n.Kind != yaml.ScalarNode {
				return fmt.Errorf("token list entries must be strings")
			}
			out = append(out, splitCSV(n.Value)...)
		}
		*t = out
		return nil
	case yaml.AliasNode:
		return t.UnmarshalYAML(value.Alias)
	default:
		return fmt.Errorf("token must be a string or a list of strings")
	}
}

// Load reads configuration from config.yaml and overrides with environment variables.
func Load() (*Config, error) {
	return LoadFrom("config.yaml")
}

// LoadFrom reads configuration from a YAML file and overrides with environment variables.
func LoadFrom(path string) (*Config, error) {
	cfg := configFile{}
	cfg.Server.Port = "8080"
	cfg.Database.URL = "" // must be set via config.yaml or DATABASE_URL env
	cfg.Redis.URL = "redis://localhost:6379/0"
	cfg.Docker.Host = "unix:///var/run/docker.sock"
	// Public resolvers by default so name resolution does not depend on the
	// container runtime's embedded DNS. Validated below; an empty list keeps
	// Docker/Podman's embedded resolver.
	cfg.DNS.Mode = "plain"
	cfg.DNS.Servers = []string{"1.1.1.1", "8.8.8.8", "9.9.9.9"}
	cfg.CORS.Origin = "http://localhost:8080"
	cfg.Session.DefaultMin = 10
	cfg.Session.MaxMin = 30
	cfg.Session.ExtendMin = 5
	// Timer is on by default: every existing deployment keeps countdown,
	// extend and max-duration behavior unless the operator opts out.
	cfg.Session.Timer = true
	cfg.Session.InactivityMin = 5
	cfg.Session.Resolution = "1280x720"
	cfg.Session.NetworkLogMaxEntries = NetworkLogMaxEntriesDefault
	// Recon is available unless an operator disables it: nothing leaves the
	// sandbox until a caller names a host.
	cfg.Intel.Enabled = true
	// Hard cap for launch resolutions: a BGRA frame is w*h*4 bytes; a 3456x2234
	// capture OOM-kills a 2 GB container within seconds of the first viewer.
	cfg.Session.MaxResolution = "1920x1080"
	// Warm pool is opt-in: idle containers cost real RAM (2 GB limit each),
	// so operators turn it on deliberately.
	cfg.WarmPool.Enabled = false
	cfg.WarmPool.Size = 1
	cfg.Browser.Type = "chromium"
	cfg.Browser.Theme = "dark"
	cfg.Browser.Image = DefaultBrowserImage
	cfg.Logging.Level = "info"

	// Resource capture is opt-in: archival writes real bytes to the host disk.
	cfg.Capture.Enabled = false
	cfg.Capture.MaxFileBytes = capture.DefaultMaxFileBytes
	cfg.Capture.MaxRecordBytes = capture.DefaultMaxRecordBytes
	cfg.Capture.TotalQuotaBytes = capture.DefaultTotalQuotaBytes
	cfg.Capture.RetentionDays = int(capture.DefaultRetention / (24 * time.Hour))

	cfg.Browser.Chromium = BrowserEntry{Enabled: true}

	// Settings defaults
	cfg.Settings.ResolutionVisible = true
	cfg.Settings.BrowserVisible = true
	cfg.Settings.TransportVisible = true
	cfg.Settings.DefaultTransport = "isola"
	cfg.Settings.Transports = []OptionEntry{
		{Value: "isola", Label: "Isola"},
	}
	cfg.Settings.Resolutions = []OptionEntry{
		{Value: "1920x1080", Label: "1080p"},
		{Value: "1280x720", Label: "720p"},
	}

	// Load from YAML file
	if data, err := os.ReadFile(path); err == nil {
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return nil, fmt.Errorf("config: failed to parse %s: %w", path, err)
		}
	}

	// Environment variable overrides for per-browser enabled flags
	// Must apply before browserOptions is built below
	cfg.Browser.Chromium.Enabled = envOrDefaultBool("BROWSER_CHROMIUM_ENABLED", cfg.Browser.Chromium.Enabled)

	// Auto-generate browser options from enabled browser entries
	browserLabels := map[string]string{
		"chromium": "Chromium",
	}
	var browserOptions []OptionEntry
	entries := map[string]BrowserEntry{
		"chromium": cfg.Browser.Chromium,
	}
	for key, entry := range entries {
		if entry.Enabled {
			label := browserLabels[key]
			browserOptions = append(browserOptions, OptionEntry{Value: key, Label: label})
		}
	}

	cfg2 := &Config{
		Port:              envOrDefault("PORT", cfg.Server.Port),
		DatabaseURL:       envOrDefault("DATABASE_URL", cfg.Database.URL),
		RedisURL:          envOrDefault("REDIS_URL", cfg.Redis.URL),
		DockerHost:        envOrDefault("DOCKER_HOST", cfg.Docker.Host),
		DNSServers:        envOrDefaultList("DNS_SERVERS", cfg.DNS.Servers),
		DNSMode:           strings.ToLower(envOrDefault("DNS_MODE", cfg.DNS.Mode)),
		CORSOrigin:        envOrDefault("CORS_ORIGIN", cfg.CORS.Origin),
		JWTSecret:         envOrDefault("JWT_SECRET", ""),
		SessionDefaultMin: envOrDefaultInt("SESSION_DEFAULT_MIN", cfg.Session.DefaultMin),
		SessionMaxMin:     envOrDefaultInt("SESSION_MAX_MIN", cfg.Session.MaxMin),
		SessionExtendMin:  envOrDefaultInt("SESSION_EXTEND_MIN", cfg.Session.ExtendMin),
		SessionTimer:      envOrDefaultBool("SESSION_TIMER", cfg.Session.Timer),
		InactivityMin:     envOrDefaultInt("INACTIVITY_MIN", cfg.Session.InactivityMin),
		MaxSessions:       envOrDefaultInt("MAX_SESSIONS", 0),
		NetworkLogMaxEntries: normalizeNetworkLogMaxEntries(
			envOrDefaultInt("NETWORK_LOG_MAX_ENTRIES", cfg.Session.NetworkLogMaxEntries),
		),
		IntelEnabled:    envOrDefaultBool("INTEL_ENABLED", cfg.Intel.Enabled),
		Resolution:      envOrDefault("RESOLUTION", cfg.Session.Resolution),
		ResolutionMax:   envOrDefault("MAX_RESOLUTION", cfg.Session.MaxResolution),
		WarmPoolEnabled: envOrDefaultBool("WARM_POOL_ENABLED", cfg.WarmPool.Enabled),
		WarmPoolSize: func() int {
			sz := envOrDefaultInt("WARM_POOL_SIZE", cfg.WarmPool.Size)
			if sz < 1 {
				sz = 1
			}
			return sz
		}(),
		WarmPoolTorSize: func() int {
			// Unset means one: a Tor claim cannot disable the proxy after boot, so
			// without a Tor-baked box every Tor launch pays the circuit gate.
			sz := 1
			if cfg.WarmPool.TorSize != nil {
				sz = *cfg.WarmPool.TorSize
			}
			sz = envOrDefaultInt("WARM_POOL_TOR_SIZE", sz)
			if sz < 0 {
				sz = 0
			}
			return sz
		}(),
		BrowserType:  envOrDefault("BROWSER_TYPE", cfg.Browser.Type),
		BrowserTheme: envOrDefault("BROWSER_THEME", cfg.Browser.Theme),
		BrowserImage: envOrDefault("BROWSER_IMAGE", cfg.Browser.Image),
		Browsers: map[string]BrowserEntry{
			"chromium": cfg.Browser.Chromium,
		},
		AuthEnabled:          envOrDefaultBool("AUTH_ENABLED", false),
		ResolutionVisible:    cfg.Settings.ResolutionVisible,
		Resolutions:          cfg.Settings.Resolutions,
		BrowserVisible:       cfg.Settings.BrowserVisible,
		BrowserOptions:       browserOptions,
		TransportVisible:     cfg.Settings.TransportVisible,
		TransportOptions:     cfg.Settings.Transports,
		DefaultTransport:     envOrDefault("DEFAULT_TRANSPORT", cfg.Settings.DefaultTransport),
		IsolaTabs:            cfg.Settings.IsolaTabs,
		DisableURLValidation: envOrDefaultBool("DISABLE_URL_VALIDATION", false),
		LogLevel:             envOrDefault("LOG_LEVEL", cfg.Logging.Level),
		RateLimitingEnabled:  envOrDefaultBool("RATE_LIMITING_ENABLED", cfg.Modules.RateLimiting),
		MCPEnabled:           envOrDefaultBool("MCP_ENABLED", cfg.MCP.Enabled),
		MCPTokens:            envOrDefaultList("MCP_TOKEN", []string(cfg.MCP.Token)),
		APITokens:            envOrDefaultList("API_TOKEN", []string(cfg.API.Token)),
		ModulesDir:           envOrDefault("MODULES_DIR", ""),
		Capture:              loadCaptureConfig(cfg.Capture),
	}

	// Fail closed: authentication cannot be enabled with a missing or weak
	// signing secret. This prevents shipping a default/guessable JWT secret.
	if cfg2.AuthEnabled && len(cfg2.JWTSecret) < 32 {
		return nil, fmt.Errorf("config: AUTH_ENABLED=true requires JWT_SECRET of at least 32 characters (generate with: openssl rand -hex 32)")
	}

	secrets, err := loadNamedSecrets(cfg.MCP.Secrets)
	if err != nil {
		return nil, err
	}
	cfg2.Secrets = secrets

	if cfg2.MCPEnabled {
		if err := validateSecrets("MCP_TOKEN", cfg2.MCPTokens, true); err != nil {
			return nil, err
		}
	}
	if err := validateSecrets("API_TOKEN", cfg2.APITokens, false); err != nil {
		return nil, err
	}

	// Reject malformed resolvers up front: `docker run --dns` would otherwise
	// fail every session at container-create time with an opaque error.
	switch cfg2.DNSMode {
	case "plain":
		for _, server := range cfg2.DNSServers {
			if net.ParseIP(server) == nil {
				return nil, fmt.Errorf("config: invalid DNS server %q (dns.servers / DNS_SERVERS must contain IP addresses in plain mode)", server)
			}
		}
	case "tls", "https":
		// Server entries are validated (as IPs, hostnames, or URLs) when the
		// forwarder is built at startup.
		if len(cfg2.DNSServers) == 0 {
			return nil, fmt.Errorf("config: dns.mode=%s requires at least one dns.servers entry", cfg2.DNSMode)
		}
	default:
		return nil, fmt.Errorf("config: invalid dns.mode %q (want plain, tls, or https)", cfg2.DNSMode)
	}

	// Tor exit-country default for tor_enabled sessions. Validated here so a typo
	// fails startup instead of every Tor session launch (the same normalizer
	// guards the per-session tor_country and the orchestrator args).
	torCountry, err := NormalizeTorCountry(envOrDefault("TOR_EXIT_COUNTRY", cfg.Tor.ExitCountry))
	if err != nil {
		return nil, fmt.Errorf("config: tor.exit_country / TOR_EXIT_COUNTRY: %w", err)
	}
	cfg2.TorExitCountry = torCountry

	// Page-identity defaults. Validated at startup so a typo fails the boot
	// instead of every session (the same normalizers guard the per-session
	// timezone/locale and the streamer's CDP overrides).
	timezone, err := NormalizeTimezone(envOrDefault("SESSION_TIMEZONE", cfg.Session.Timezone))
	if err != nil {
		return nil, fmt.Errorf("config: session.timezone / SESSION_TIMEZONE: %w", err)
	}
	cfg2.SessionTimezone = timezone
	locale, err := NormalizeLocale(envOrDefault("SESSION_LOCALE", cfg.Session.Locale))
	if err != nil {
		return nil, fmt.Errorf("config: session.locale / SESSION_LOCALE: %w", err)
	}
	cfg2.SessionLocale = locale

	if caFile := strings.TrimSpace(envOrDefault("INTEL_CA_FILE", cfg.Intel.CAFile)); caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("config: intel.ca_file: %w", err)
		}
		cfg2.IntelCAPEM = string(pem)
	}
	if caFile := strings.TrimSpace(envOrDefault("SESSION_CA_FILE", cfg.Session.CAFile)); caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("config: session.ca_file: %w", err)
		}
		cfg2.SessionCAPEM = string(pem)
	}

	return cfg2, nil
}

// normalizeNetworkLogMaxEntries keeps the capture window in a usable range:
// a missing or non-positive value falls back to the default, and an absurd
// value is capped instead of letting one session pin unbounded memory.
func normalizeNetworkLogMaxEntries(n int) int {
	if n <= 0 {
		return NetworkLogMaxEntriesDefault
	}
	if n > NetworkLogMaxEntriesMax {
		return NetworkLogMaxEntriesMax
	}
	return n
}

func envOrDefault(key, defaultVal string) string {
	if val := getenv(key); val != "" {
		return val
	}
	return defaultVal
}

func envOrDefaultInt(key string, defaultVal int) int {
	if val := getenv(key); val != "" {
		var n int
		if _, err := fmt.Sscanf(val, "%d", &n); err == nil {
			return n
		}
	}
	return defaultVal
}

func envOrDefaultInt64(key string, defaultVal int64) int64 {
	if val := getenv(key); val != "" {
		var n int64
		if _, err := fmt.Sscanf(val, "%d", &n); err == nil {
			return n
		}
	}
	return defaultVal
}

func envOrDefaultBool(key string, defaultVal bool) bool {
	if val := getenv(key); val != "" {
		return val == "true" || val == "1"
	}
	return defaultVal
}

// envOrDefaultList returns a comma-separated env var split into a trimmed list
// of non-empty entries, or the provided default when the var is unset.
func envOrDefaultList(key string, defaultVal []string) []string {
	val := getenv(key)
	if val == "" {
		return defaultVal
	}
	return splitCSV(val)
}

func splitCSV(val string) []string {
	parts := strings.Split(val, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// validateSecrets checks optional or required bearer secrets. required means
// at least one token must be present (MCP when enabled). Every present token
// must be at least 32 characters; values are never included in the error.
func validateSecrets(name string, tokens []string, required bool) error {
	if required && len(tokens) == 0 {
		return fmt.Errorf("config: %s requires at least one token of at least 32 characters (generate with: openssl rand -hex 32)", name)
	}
	for _, tok := range tokens {
		if len(tok) < 32 {
			return fmt.Errorf("config: each %s must be at least 32 characters when set (generate with: openssl rand -hex 32)", name)
		}
	}
	return nil
}

// firstNonEmpty returns the first non-empty string. Useful for layering
// env var overrides on top of config file values.
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// boolPtrOrDefault resolves a *bool from a YAML config file with a default.
// If the env var is set, it wins; otherwise if the config pointer is non-nil
// it wins; otherwise the default is used.
func boolPtrOrDefault(envVal string, cfgPtr *bool, defaultVal bool) bool {
	if envVal != "" {
		return envVal == "true" || envVal == "1"
	}
	if cfgPtr != nil {
		return *cfgPtr
	}
	return defaultVal
}
