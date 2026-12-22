// Real-browser test of the endpoints behind the MCP tools snapshot, click and
// type: long pages, off-screen and covered elements, refs across page changes,
// and replacing a field. Only a real Chromium has the layout and hit testing
// these depend on.
//
// Opt-in like the typing test, with the same image and resolution overrides:
//
//	ISOLA_INPUT_E2E=1 go test -run TestSandboxAgentLoop -v .
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSandboxAgentLoop(t *testing.T) {
	if os.Getenv(inputE2EEnv) != "1" {
		t.Skipf("set %s=1 to run the agent loop test (needs Docker)", inputE2EEnv)
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatalf("docker not on PATH: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	name := fmt.Sprintf("isola-agent-e2e-%d", time.Now().UnixNano())
	runE2E(ctx, t, "docker", fpsE2EDockerRunArgs(envOrE2E(inputE2EImage, "isola-browser:electron"),
		name, inputE2ESite, envOrE2E(inputE2ERes, "1280x720"))...)
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })

	streamPort := waitE2EPort(ctx, t, name, "5900/tcp")
	cdpPort := waitE2EPort(ctx, t, name, "9223/tcp")
	waitE2EStreamer(t, ctx, streamPort)
	page := dialE2EPage(t, ctx, cdpPort, inputE2ESite)
	waitE2EPageLoaded(t, page)

	agentLoop(t, "http://127.0.0.1:"+streamPort, func(expr string) string { return mustEval(t, page, expr) })
}

const agentFixture = `(() => {
	document.body.innerHTML = '';
	window.__hits = [];
	const add = (tag, text, parent) => {
		const el = document.createElement(tag);
		el.textContent = text;
		if (tag === 'button') el.onclick = () => window.__hits.push(text);
		(parent || document.body).appendChild(el);
		return el;
	};
	document.documentElement.style.scrollBehavior = 'smooth';
	const field = add('input', '');
	field.id = 'email';
	field.setAttribute('aria-label', 'Email');
	field.value = 'old@example.com';
	field.style.cssText = 'display:block;width:300px';
	const pass = add('input', '');
	pass.type = 'password';
	pass.setAttribute('aria-label', 'Password');
	add('button', 'Cancel');
	const label = add('label', 'Accept terms');
	const box = document.createElement('input');
	box.type = 'checkbox';
	box.id = 'terms';
	box.style.cssText = 'position:absolute;opacity:0;width:0;height:0';
	label.prepend(box);
	for (let i = 0; i < 600; i++) add('p', 'Paragraph ' + i);
	add('button', 'Checkout');
	return 'ok';
})()`

// agentLoop drives the streamer at base as the MCP server does. eval runs in the
// page, to check what the page saw rather than what the endpoint claimed.
func agentLoop(t *testing.T, base string, eval func(string) string) {
	call := func(method, path, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, strings.TrimSpace(string(out))
	}
	find := func(name string) (string, int) {
		t.Helper()
		code, out := call(http.MethodGet, "/snapshot?interactive_only=1&limit=1&contains="+url.QueryEscape(name), "")
		var snap struct {
			Nodes []snapshotNode `json:"nodes"`
			Total int            `json:"total"`
		}
		if code != http.StatusOK || json.Unmarshal([]byte(out), &snap) != nil {
			t.Fatalf("snapshot %q: %d %s", name, code, out)
		}
		if len(snap.Nodes) == 0 {
			return "", 0
		}
		return snap.Nodes[0].Ref, snap.Total
	}
	mustFind := func(name string) string {
		t.Helper()
		ref, _ := find(name)
		if ref == "" {
			t.Fatalf("snapshot has no control named %q", name)
		}
		return ref
	}
	eventually := func(what, expr, want string) {
		t.Helper()
		got := ""
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if got = eval(expr); got == want {
				return
			}
		}
		t.Fatalf("%s: page has %q, want %q", what, got, want)
	}
	ref := func(r string) string { return fmt.Sprintf(`{"ref":%q}`, r) }
	const hits = `window.__hits.join(',')`

	// The browser and the streamer's CDP client may still be settling.
	ready := false
	for attempt := 0; attempt < 40 && !ready; attempt++ {
		if eval(`window.__hits ? 'ok' : 'gone'`) != "ok" {
			eval(agentFixture)
		}
		time.Sleep(300 * time.Millisecond)
		code, _ := call(http.MethodGet, "/snapshot?limit=1", "")
		ready = code == http.StatusOK && eval(`window.__hits ? 'ok' : 'gone'`) == "ok"
	}
	if !ready {
		t.Fatal("page or streamer never became ready")
	}

	// A control after hundreds of paragraphs is found, scrolled to and hit.
	if code, out := call(http.MethodPost, "/click", ref(mustFind("Checkout"))); code != http.StatusOK {
		t.Fatalf("click below the fold: %d %s", code, out)
	}
	eventually("click below the fold", hits, "Checkout")

	// A control drawn by its label is reached through the label.
	if code, out := call(http.MethodPost, "/click", ref(mustFind("Accept terms"))); code != http.StatusOK {
		t.Fatalf("click hidden checkbox: %d %s", code, out)
	}
	eventually("hidden checkbox", `String(document.getElementById('terms').checked)`, "true")

	// A page change and another read of the tree leave a ref on its element.
	cancel := mustFind("Cancel")
	eval(`(() => { const b = document.createElement('button'); b.textContent = 'Subscribe';
		b.onclick = () => window.__hits.push('Subscribe'); document.body.prepend(b); return 'ok'; })()`)
	call(http.MethodGet, "/links", "")
	if again := mustFind("Cancel"); again != cancel {
		t.Errorf("Cancel was %s, now %s", cancel, again)
	}
	if code, out := call(http.MethodPost, "/click", ref(cancel)); code != http.StatusOK {
		t.Fatalf("click after a page change: %d %s", code, out)
	}
	eventually("click after a page change", hits, "Checkout,Cancel")

	// Typing into a field replaces it; append adds to it.
	email := mustFind("Email")
	code, out := call(http.MethodPost, "/type", fmt.Sprintf(`{"ref":%q,"text":"new@example.com"}`, email))
	if code != http.StatusOK || !strings.Contains(out, `"value":"new@example.com"`) {
		t.Errorf("type: %d %s, want the new value back", code, out)
	}
	eventually("type replaces", `document.getElementById('email').value`, "new@example.com")
	call(http.MethodPost, "/type", fmt.Sprintf(`{"ref":%q,"text":".au","append":true}`, email))
	eventually("type appends", `document.getElementById('email').value`, "new@example.com.au")
	if _, out := call(http.MethodPost, "/type", fmt.Sprintf(`{"ref":%q,"text":"hunter2"}`, mustFind("Password"))); strings.Contains(out, "hunter2") || !strings.Contains(out, `"length":7`) {
		t.Errorf("password answer = %s, want its length only", out)
	}

	// A covered element is refused, naming what covers it, and nothing is clicked.
	eval(`(() => { const d = document.createElement('div'); d.id = 'consent'; d.textContent = 'Cookies';
		d.style.cssText = 'position:fixed;inset:0;background:#fff;z-index:9'; document.body.appendChild(d); return 'ok'; })()`)
	if code, out := call(http.MethodPost, "/click", ref(cancel)); code != http.StatusConflict || !strings.Contains(out, "div#consent") {
		t.Errorf("covered click: %d %s, want 409 naming div#consent", code, out)
	}
	eval(`document.getElementById('consent').remove(); 'ok'`)

	// A removed element, and any ref after a new document, is unknown.
	eval(`[...document.querySelectorAll('button')].find((b) => b.textContent === 'Cancel').remove(); 'ok'`)
	if code, out := call(http.MethodPost, "/click", ref(cancel)); code != http.StatusBadRequest || !strings.Contains(out, "unknown ref") {
		t.Errorf("click a removed element: %d %s, want unknown ref", code, out)
	}
	eval(`location.reload(); 'ok'`)
	time.Sleep(3 * time.Second)
	if code, out := call(http.MethodPost, "/click", ref(email)); code != http.StatusBadRequest || !strings.Contains(out, "unknown ref") {
		t.Errorf("click after reload: %d %s, want unknown ref", code, out)
	}
}
