package orchestrator

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestParseTorExit pins the "<ip> <country>" contract the exit script prints:
// a valid IP is required, an unknown country ("??") becomes empty, and any
// other shape is rejected so a broken probe never reports a guessed exit.
func TestParseTorExit(t *testing.T) {
	tests := []struct {
		name        string
		out         string
		wantOK      bool
		wantIP      string
		wantCountry string
	}{
		{name: "ip and country", out: "185.220.101.5 DE\n", wantOK: true, wantIP: "185.220.101.5", wantCountry: "de"},
		{name: "unknown country is empty", out: "185.220.101.5 ??\n", wantOK: true, wantIP: "185.220.101.5"},
		{name: "ipv6 exit", out: "2001:db8::1 se\n", wantOK: true, wantIP: "2001:db8::1", wantCountry: "se"},
		{name: "empty output", out: "", wantOK: false},
		{name: "invalid ip", out: "not-an-ip se\n", wantOK: false},
		{name: "extra fields rejected", out: "185.220.101.5 se extra\n", wantOK: false},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseTorExit(tt.out)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if got.IP != tt.wantIP || got.Country != tt.wantCountry {
				t.Fatalf("got %+v, want ip=%q country=%q", got, tt.wantIP, tt.wantCountry)
			}
		})
	}
}

// TestTorExitScriptPicksBrowserCircuit runs the real probe script against a stub
// control port. Tor's own single-hop IS_INTERNAL/ONEHOP_TUNNEL circuits are listed
// after the browser's exit circuit and must not be reported as the session's exit.
func TestTorExitScriptPicksBrowserCircuit(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	for _, tool := range []string{"awk", "sed", "tr"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not available")
		}
	}
	dir := t.TempDir()
	stub := filepath.Join(dir, "socat")
	// Reads the commands the probe sends and answers like Tor's control port.
	const stubSrc = `#!/bin/sh
input=$(cat)
case "$input" in
  *"GETINFO circuit-status"*)
    printf '250+circuit-status=\r\n5 BUILT $AAAA~guard,$BBBB~exit1 BUILD_FLAGS=NEED_CAPACITY PURPOSE=GENERAL\r\n9 BUILT $CCCC~onehop BUILD_FLAGS=ONEHOP_TUNNEL,IS_INTERNAL PURPOSE=GENERAL\r\n.\r\n250 OK\r\n' ;;
  *"ns/id/BBBB"*)
    printf '250+ns/id/BBBB=\r\nr exit1 BBBB ZZZZ 2026-12-01 10:00:00 203.0.113.7 9001 0\r\n.\r\n250 OK\r\n' ;;
  *"ip-to-country/203.0.113.7"*)
    printf '250-ip-to-country/203.0.113.7=se\r\n250 OK\r\n' ;;
  *"ns/id/CCCC"*)
    printf '250+ns/id/CCCC=\r\nr onehop CCCC ZZZZ 2026-12-01 10:00:00 198.51.100.9 9001 0\r\n.\r\n250 OK\r\n' ;;
  *) printf '512 Unrecognized\r\n' ;;
esac
`
	if err := os.WriteFile(stub, []byte(stubSrc), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", torExitScript)
	cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "203.0.113.7 se" {
		t.Fatalf("probe output = %q, want %q", got, "203.0.113.7 se")
	}
}
