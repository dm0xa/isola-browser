package orchestrator

import (
	"context"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/dm0xa/isola-browser/backend/pkg/models"
)

// torExitScript runs inside a Tor-enabled sandbox and asks its own control port
// which exit relay the newest browser circuit leaves through. It prints
// "<ip> <country>" on success and nothing otherwise. The control port is
// loopback-only and unauthenticated (CookieAuthentication 0), the same channel
// the bootstrap gate already uses. Circuit IDs are ascending, so the last BUILT
// GENERAL circuit listed is the most recent one. IS_INTERNAL and ONEHOP_TUNNEL
// circuits are Tor's own single-hop tunnels, not the browser's, so they are
// skipped: picking one reports the wrong relay.
const torExitScript = `
ctl() { printf 'AUTHENTICATE\r\n%s\r\nQUIT\r\n' "$1" | socat -T 3 - TCP:127.0.0.1:9051 2>/dev/null | tr -d '\r'; }
fp=$(ctl 'GETINFO circuit-status' | awk '$2=="BUILT" && /PURPOSE=GENERAL/ && !/IS_INTERNAL|ONEHOP_TUNNEL/ {path=$3} END {n=split(path, hops, ","); if (n>0) {h=hops[n]; sub(/^\$/, "", h); sub(/[~=].*/, "", h); print h}}')
[ -n "$fp" ] || exit 0
ip=$(ctl "GETINFO ns/id/$fp" | awk '$1=="r" {print $7; exit}')
[ -n "$ip" ] || exit 0
cc=$(ctl "GETINFO ip-to-country/$ip" | sed -n 's/.*ip-to-country\/[^=]*=//p' | head -1)
echo "$ip ${cc:-??}"
`

// torCountryPattern accepts an ISO 3166-1 alpha-2 code. Tor's GeoIP data
// answers "??" for an unknown address; that becomes an empty country.
var torCountryPattern = regexp.MustCompile(`^[a-z]{2}$`)

// TorExit reports the Tor exit relay a session's circuit uses. ok is false when
// the sandbox has no built general circuit yet, the probe fails, or its output
// is malformed; the caller then leaves the exit unknown rather than guessing.
func (o *Orchestrator) TorExit(ctx context.Context, containerID string) (models.TorExit, bool) {
	if containerID == "" {
		return models.TorExit{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := o.dockerCmd(ctx, "exec", containerID, "bash", "-c", torExitScript).Output()
	if err != nil {
		return models.TorExit{}, false
	}
	return parseTorExit(string(out))
}

// parseTorExit reads the "<ip> <country>" line the exit script prints.
func parseTorExit(out string) (models.TorExit, bool) {
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return models.TorExit{}, false
	}
	ip := net.ParseIP(fields[0])
	if ip == nil {
		return models.TorExit{}, false
	}
	country := strings.ToLower(fields[1])
	if !torCountryPattern.MatchString(country) {
		country = ""
	}
	return models.TorExit{IP: ip.String(), Country: country}, true
}
