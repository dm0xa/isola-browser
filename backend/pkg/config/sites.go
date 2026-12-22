package config

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// Session modes. Hostile is the default: pages are assumed malicious and are
// shown even when their certificate is broken. Restricted checks certificates and
// can limit which sites the session opens.
const (
	ModeHostile    = "hostile"
	ModeRestricted = "restricted"
)

// maxAllowedSites bounds the list, which travels in the container environment.
const maxAllowedSites = 50

var siteLabelPattern = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)

// NormalizeSites validates the sites a restricted session may open: plain host
// names, lowercase and de-duplicated. A URL, port, wildcard or IP address is an
// error, so that a list never means something other than what it says.
func NormalizeSites(raw []string) ([]string, error) {
	sites := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, entry := range raw {
		site := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry)), ".")
		if !validSite(site) {
			return nil, fmt.Errorf("invalid site %q (want a host name such as example.com, without scheme, port, path or wildcard; subdomains are included)", entry)
		}
		if !seen[site] {
			seen[site] = true
			sites = append(sites, site)
		}
	}
	if len(sites) > maxAllowedSites {
		return nil, fmt.Errorf("too many sites (max %d)", maxAllowedSites)
	}
	return sites, nil
}

func validSite(site string) bool {
	labels := strings.Split(site, ".")
	if len(site) > 253 || len(labels) < 2 || net.ParseIP(site) != nil {
		return false
	}
	for _, label := range labels {
		if !siteLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

// SiteAllowed reports whether rawURL is on one of the sites or a subdomain of
// one. An empty list allows every site. The sandbox enforces the same rule on
// every page load (electron-runner/src/site_limits.js); checking here gives the
// caller an error instead of a page that does not change.
func SiteAllowed(sites []string, rawURL string) bool {
	if len(sites) == 0 {
		return true
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	for _, site := range sites {
		if host == site || strings.HasSuffix(host, "."+site) {
			return true
		}
	}
	return false
}
