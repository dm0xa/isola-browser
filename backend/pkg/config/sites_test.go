package config

import (
	"fmt"
	"reflect"
	"testing"
)

func TestNormalizeSites(t *testing.T) {
	t.Parallel()

	got, err := NormalizeSites([]string{" Example.com ", "example.com.", "shop.example.org", "xn--bcher-kva.de"})
	if want := []string{"example.com", "shop.example.org", "xn--bcher-kva.de"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}

	for _, bad := range []string{
		"", " ", "com", "localhost", "*.example.com", "https://example.com", "example.com/path",
		"example.com:443", "a@example.com", "10.0.0.1", "[::1]", "bücher.de", "a,b.com", "-a.com", "a..com", ".example.com",
		"example.com\nX=1",
	} {
		if got, err := NormalizeSites([]string{bad}); err == nil {
			t.Errorf("%q accepted as %v", bad, got)
		}
	}

	many := make([]string, maxAllowedSites+1)
	for i := range many {
		many[i] = fmt.Sprintf("s%d.example.com", i)
	}
	if _, err := NormalizeSites(many); err == nil {
		t.Error("an oversized list must be rejected")
	}
}

func TestSiteAllowed(t *testing.T) {
	t.Parallel()
	sites := []string{"example.com"}
	for url, want := range map[string]bool{
		"https://example.com/":           true,
		"http://WWW.Example.com:8080/x":  true,
		"https://example.com./":          true,
		"https://notexample.com/":        false,
		"https://example.com.evil.test/": false,
		"https://example.com@evil.test/": false,
		"://":                            false,
	} {
		if got := SiteAllowed(sites, url); got != want {
			t.Errorf("%s = %v, want %v", url, got, want)
		}
	}
	if !SiteAllowed(nil, "https://anything.test/") {
		t.Error("no list means no limit")
	}
}
