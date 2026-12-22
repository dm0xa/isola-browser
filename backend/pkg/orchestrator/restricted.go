package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// ErrModeUnsupported means the running browser image does not enforce what the
// session asked for, usually because it is older than the control plane.
var ErrModeUnsupported = errors.New("browser image does not enforce restricted mode")

// restrictedSessionArgs turns on certificate checks and the site limits. Nothing
// is passed for a hostile session, so its container is unchanged. Pure function.
func restrictedSessionArgs(restricted bool, sites []string) []string {
	if !restricted {
		return nil
	}
	args := []string{"-e", "ISOLA_STRICT_CERTS=1"}
	if len(sites) > 0 {
		args = append(args, "-e", "ISOLA_ALLOWED_SITES="+strings.Join(sites, ","))
	}
	return args
}

// ConfirmRestricted asks the sandbox which limits it enforces and fails unless
// they are the requested ones. An older image ignores the environment above
// without a word, and the session would run without its limits.
func (o *Orchestrator) ConfirmRestricted(ctx context.Context, host string, port int, sites []string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, streamerURL(host, port, "/limits"), nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: identityUpstreamTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("limits request: %w", err)
	}
	defer resp.Body.Close()
	var got struct {
		StrictCerts  bool     `json:"strict_certs"`
		AllowedSites []string `json:"allowed_sites"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 64<<10)).Decode(&got) != nil {
		return fmt.Errorf("%w (status %d)", ErrModeUnsupported, resp.StatusCode)
	}
	if !got.StrictCerts || !slices.Equal(got.AllowedSites, sites) {
		return fmt.Errorf("%w (reported %+v)", ErrModeUnsupported, got)
	}
	return nil
}
