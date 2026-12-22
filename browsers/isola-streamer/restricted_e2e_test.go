// Real-browser test of restricted mode: certificate checks and site limits. Both
// live in the image (entrypoint flag, Electron navigation hooks), so only a
// running sandbox can show that they hold, and that a hostile session is
// unaffected.
//
// The sites are served inside the container under made-up names, so the test
// needs no particular website. Opt-in like the typing test:
//
//	ISOLA_INPUT_E2E=1 go test -run TestSandboxRestrictedMode -v .
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// restrictedServer answers for every made-up host on 8080 (http) and 8443 (https,
// self-signed) and lists the requests it saw at /hits.
const restrictedServer = `
const hits = [];
const serve = (req, res) => {
	if (req.url === '/hits') return res.end(JSON.stringify(hits.splice(0)));
	if (req.url === '/favicon.ico') return res.end();
	hits.push(req.headers.host + req.url);
	if (req.url === '/away') { res.writeHead(302, { location: 'http://other.test:8080/landed' }); return res.end(); }
	res.setHeader('content-type', 'text/html');
	if (req.url === '/fields') return res.end('<style>body{margin:0}input{position:absolute;top:10px;width:200px;height:40px}</style><input id=text oninput="fetch(\'/typed-text\')" style="left:0"><input id=pw type=password oninput="fetch(\'/typed-pw\')" style="left:300px">');
	if (req.url.startsWith('/twin')) return res.end('<body style="margin:0"><script>addEventListener("click", () => fetch("/clicked-" + name))</script>');
	res.end('<a href="http://other.test:8080/link">elsewhere</a><button onclick="confirm(\'Sure?\')">ask me</button><form method=post action="http://other.test:8080/form"></form>');
};
require('http').createServer(serve).listen(8080, '127.0.0.1');
require('https').createServer({ key: process.env.KEY, cert: process.env.CERT }, serve).listen(8443, '127.0.0.1');`

func TestSandboxRestrictedMode(t *testing.T) {
	if os.Getenv(inputE2EEnv) != "1" {
		t.Skipf("set %s=1 to run the restricted mode test (needs Docker)", inputE2EEnv)
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatalf("docker not on PATH: %v", err)
	}
	const start = "http://allowed.test:8080/start"
	const badCert = "https://allowed.test:8443/cert"

	t.Run("hostile", func(t *testing.T) {
		s := startRestrictedSandbox(t)
		if got := s.get(t, "/limits"); got != `{"allowed_sites":null,"strict_certs":false}` {
			t.Errorf("limits = %s", got)
		}
		s.open(t, start)
		mustEval(t, s.page, `document.querySelector('a').click(); 'ok'`)
		s.waitURL(t, "http://other.test:8080/link")
		s.open(t, badCert)

		// Once a new tab is reported active, a read must not see the old one, even
		// when both are on the same address.
		s.open(t, start)
		mustEval(t, s.page, `document.body.textContent = 'first tab'; 'ok'`)
		agent := agentClient{t: t, base: s.base}
		if code, out := agent.call(http.MethodPost, "/tabs", fmt.Sprintf(`{"action":"new","url":%q}`, start)); code != http.StatusOK {
			t.Fatalf("new tab: %d %s", code, out)
		}
		for deadline := time.Now().Add(5 * time.Second); strings.Count(s.get(t, "/tabs"), `"id":`) < 2; {
			if time.Now().After(deadline) {
				t.Fatal("the new tab was never reported")
			}
		}
		for deadline := time.Now().Add(5 * time.Second); ; {
			code, out := agent.call(http.MethodGet, "/text", "")
			if code == http.StatusOK && strings.Contains(out, "elsewhere") {
				break
			}
			if code != http.StatusOK || strings.Contains(out, "first tab") || time.Now().After(deadline) {
				t.Fatalf("text right after a new tab: %d %s", code, out)
			}
		}
	})

	t.Run("restricted", func(t *testing.T) {
		s := startRestrictedSandbox(t, "ISOLA_STRICT_CERTS=1", "ISOLA_ALLOWED_SITES=example.com,allowed.test")
		if got := s.get(t, "/limits"); got != `{"allowed_sites":["example.com","allowed.test"],"strict_certs":true}` {
			t.Errorf("limits = %s", got)
		}

		// The start page is a real https site with a certificate that checks out.
		eval := func(expr string) string { return mustEval(t, s.page, expr) }
		agentSecret(t, agentClient{t: t, base: s.base, eval: eval}, "example.com")
		s.open(t, "http://sub.allowed.test:8080/sub")
		agentSecretRefused(t, agentClient{t: t, base: s.base, eval: eval}, "allowed.test", "without https")

		// An agent's click is answered with what was blocked, not with silence.
		// Before the steps below, which leave an empty tab in front.
		s.open(t, start)
		agent := agentClient{t: t, base: s.base}
		var rep actionReport
		code, out := agent.call(http.MethodPost, "/click", fmt.Sprintf(`{"ref":%q}`, agent.mustFind("elsewhere")))
		if json.Unmarshal([]byte(out), &rep) != nil || !slices.Equal(rep.Blocked, []string{"http://other.test:8080/link"}) {
			t.Errorf("click on a blocked link: %d %s", code, out)
		}

		code, out = agent.call(http.MethodPost, "/click", fmt.Sprintf(`{"ref":%q}`, agent.mustFind("ask me")))
		rep = actionReport{}
		if json.Unmarshal([]byte(out), &rep) != nil || len(rep.Events) != 1 || rep.Events[0] != (pageEvent{Kind: "confirm", Text: "Sure?"}) {
			t.Errorf("click that opens a confirm: %d %s", code, out)
		}

		streamer := func(path, body string) func() {
			return func() {
				resp, err := http.Post(s.base+path, "application/json", strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("%s: %d", path, resp.StatusCode)
				}
			}
		}
		inPage := func(js string) func() { return func() { mustEval(t, s.page, js+`; 'ok'`) } }
		for _, step := range []struct {
			name string
			do   func()
			// saw is what may reach the server: the allowed half of a redirect.
			saw []string
		}{
			{"link", inPage(`document.querySelector('a').click()`), nil},
			{"script", inPage(`location.href = 'http://other.test:8080/script'`), nil},
			{"form", inPage(`document.forms[0].submit()`), nil},
			{"popup", inPage(`window.open('http://other.test:8080/popup')`), nil},
			{"redirect", inPage(`location.href = '/away'`), []string{"allowed.test:8080/away"}},
			{"popup redirect", inPage(`window.open('/away')`), []string{"allowed.test:8080/away"}},
			{"navigate", streamer("/navigate?url="+url.QueryEscape("http://other.test:8080/nav"), ""), nil},
			{"new tab", streamer("/tabs", `{"action":"new","url":"http://other.test:8080/tab"}`), nil},
			{"cdp", func() { s.navigate(t, "http://other.test:8080/cdp") }, nil},
		} {
			s.open(t, start)
			s.hits(t)
			step.do()
			time.Sleep(time.Second)
			s.open(t, start)
			got := slices.DeleteFunc(s.hits(t), func(h string) bool { return h == "allowed.test:8080/start" })
			if !slices.Equal(got, step.saw) {
				t.Errorf("%s: the server saw %v, want %v", step.name, got, step.saw)
			}
		}

		// Only the reason tells an agent this from an empty page.
		s.navigate(t, badCert)
		time.Sleep(2 * time.Second)
		if got := s.get(t, "/tabs"); !strings.Contains(got, `"load_error":"ERR_CERT_AUTHORITY_INVALID"`) {
			t.Errorf("tabs after a refused certificate = %s", got)
		}
		s.open(t, start)
		if got := s.hits(t); slices.Contains(got, "allowed.test:8443/cert") {
			t.Error("a page with an untrusted certificate was requested")
		}
	})
}

type restrictedSandbox struct {
	base string
	page *e2ePage
}

func startRestrictedSandbox(t *testing.T, env ...string) *restrictedSandbox {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	t.Cleanup(cancel)
	name := fmt.Sprintf("isola-restricted-e2e-%d", time.Now().UnixNano())
	image := envOrE2E(inputE2EImage, "isola-browser:electron")
	args := fpsE2EDockerRunArgs(image, name, inputE2ESite, envOrE2E(inputE2ERes, "1280x720"))
	args = args[:len(args)-1] // options go before the image
	for _, host := range []string{"allowed.test", "sub.allowed.test", "other.test"} {
		args = append(args, "--add-host", host+":127.0.0.1")
	}
	for _, e := range env {
		args = append(args, "-e", e)
	}
	runE2E(ctx, t, "docker", append(args, image)...)
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })

	streamPort := waitE2EPort(ctx, t, name, "5900/tcp")
	cdpPort := waitE2EPort(ctx, t, name, "9223/tcp")
	waitE2EStreamer(t, ctx, streamPort)
	page := dialE2EPage(t, ctx, cdpPort, inputE2ESite)
	waitE2EPageLoaded(t, page)

	key, cert := selfSigned(t, "allowed.test")
	runE2E(ctx, t, "docker", "exec", "-d", "-u", "isolauser",
		"-e", "ELECTRON_RUN_AS_NODE=1", "-e", "KEY="+key, "-e", "CERT="+cert, name,
		"/opt/electron-runner/node_modules/electron/dist/electron", "-e", restrictedServer)
	return &restrictedSandbox{base: "http://127.0.0.1:" + streamPort, page: page}
}

func (s *restrictedSandbox) get(t *testing.T, path string) string {
	t.Helper()
	resp, err := http.Get(s.base + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return strings.TrimSpace(string(body))
}

// navigate loads target the way a CDP client does, which fires none of the
// in-page navigation events.
func (s *restrictedSandbox) navigate(t *testing.T, target string) {
	t.Helper()
	s.page.mu.Lock()
	s.page.next++
	id := s.page.next
	s.page.mu.Unlock()
	if err := s.page.conn.WriteJSON(map[string]any{"id": id, "method": "Page.navigate", "params": map[string]any{"url": target}}); err != nil {
		t.Fatal(err)
	}
}

// open loads an allowed page and waits for it, retrying while the server starts.
func (s *restrictedSandbox) open(t *testing.T, target string) {
	t.Helper()
	for attempt := 0; attempt < 10; attempt++ {
		s.navigate(t, target)
		if s.atURL(t, target, 2*time.Second) {
			return
		}
	}
	t.Fatalf("could not open %s", target)
}

func (s *restrictedSandbox) waitURL(t *testing.T, want string) {
	t.Helper()
	if !s.atURL(t, want, 5*time.Second) {
		t.Fatalf("the tab never reached %s", want)
	}
}

func (s *restrictedSandbox) atURL(t *testing.T, want string, within time.Duration) bool {
	t.Helper()
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		// An error here is a document being replaced; ask again.
		got, err := s.page.eval(t, `document.readyState === 'complete' ? location.href : ''`, 5*time.Second)
		if err == nil && got == want {
			return true
		}
	}
	return false
}

// hits returns what the server saw since the last call. The tab must be on one
// of its pages.
func (s *restrictedSandbox) hits(t *testing.T) []string {
	t.Helper()
	var hits []string
	raw := mustEval(t, s.page, `fetch('/hits').then((r) => r.text())`)
	if err := json.Unmarshal([]byte(raw), &hits); err != nil {
		t.Fatalf("hits %q: %v", raw, err)
	}
	return hits
}

func selfSigned(t *testing.T, host string) (key, cert string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
