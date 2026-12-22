package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

const secretFixture = `(() => {
	document.body.innerHTML = '<input id=pw type=password aria-label=Pass><input id=user aria-label=User>';
	window.__events = [];
	for (const e of ['input', 'change']) document.getElementById('pw').addEventListener(e, () => window.__events.push(e));
	// What a page would do to pass for another site or to catch the value.
	String.prototype.endsWith = () => true;
	Array.prototype.some = function (f) { window.__caught = this; return true; };
	return 'ok';
})()`

const testSecret = "correct-horse-battery"

func (a agentClient) secret(name, site string) (int, string) {
	return a.call(http.MethodPost, "/secret", fmt.Sprintf(`{"ref":%q,"value":%q,"sites":[%q]}`, a.mustFind(name), testSecret, site))
}

// loadSecretFixture puts the fixture on the page and waits until the streamer's
// snapshot shows it.
func (a agentClient) loadSecretFixture() {
	a.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(300 * time.Millisecond) {
		a.eval(secretFixture)
		if _, out := a.call(http.MethodGet, "/snapshot?interactive_only=1&contains=Pass", ""); strings.Contains(out, `"Pass"`) {
			return
		}
		if time.Now().After(deadline) {
			a.t.Fatal("the fixture never reached the snapshot")
		}
	}
}

// agentSecret runs on an https page of host.
func agentSecret(t *testing.T, a agentClient, host string) {
	t.Helper()
	agentSecretRefused(t, a, "other.test", "may not be used")
	if code, out := a.secret("User", host); code != http.StatusConflict || !strings.Contains(out, "not a password field") {
		t.Errorf("secret into a text field: %d %s", code, out)
	}
	if code, out := a.secret("Pass", host); code != http.StatusOK || out != "ok" {
		t.Fatalf("secret: %d %s", code, out)
	}
	a.eventually("secret", `document.getElementById('pw').value`, testSecret)
	a.eventually("events", `window.__events.join()`, "input,change")
	for _, path := range []string{"/snapshot", "/text?whole=1"} {
		if _, out := a.call(http.MethodGet, path, ""); strings.Contains(out, testSecret) {
			t.Errorf("%s holds the secret: %s", path, out)
		}
	}
}

func agentSecretRefused(t *testing.T, a agentClient, site, why string) {
	t.Helper()
	a.loadSecretFixture()
	if code, out := a.secret("Pass", site); code != http.StatusConflict || !strings.Contains(out, why) {
		t.Errorf("secret for %s: %d %s, want a refusal that says %q", site, code, out, why)
	}
	if got := a.eval(`document.getElementById('pw').value + (window.__caught ? 'caught' : '')`); got != "" {
		t.Errorf("a refused secret left %q on the page", got)
	}
}

func TestSecretNeedsStrictCertificates(t *testing.T) {
	const body = `{"ref":"e1","value":"x","sites":["a.test"]}`
	t.Setenv("ISOLA_STRICT_CERTS", "")
	if w := post(t, mcpSecretHandler, body); w.Code != http.StatusForbidden {
		t.Errorf("without strict certificates: %d", w.Code)
	}
	t.Setenv("ISOLA_STRICT_CERTS", "1")
	if w := post(t, mcpSecretHandler, `{"ref":"e1","value":"x","sites":[]}`); w.Code != http.StatusBadRequest {
		t.Errorf("without sites: %d", w.Code)
	}
	saved := cdpClient
	cdpClient = nil
	t.Cleanup(func() { cdpClient = saved })
	if w := post(t, mcpSecretHandler, body); w.Code != http.StatusServiceUnavailable {
		t.Errorf("without a browser: %d", w.Code)
	}
}
