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
	"strconv"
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

	eval := func(expr string) string { return mustEval(t, page, expr) }
	agentLoop(t, "http://127.0.0.1:"+streamPort, eval)
	agentForms(t, "http://127.0.0.1:"+streamPort, eval)
	agentScreenshots(t, "http://127.0.0.1:"+streamPort, eval)
}

type agentClient struct {
	t    *testing.T
	base string
	eval func(string) string
}

func (a agentClient) call(method, path, body string) (int, string) {
	a.t.Helper()
	req, err := http.NewRequest(method, a.base+path, strings.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(out))
}

func (a agentClient) mustFind(name string) string {
	a.t.Helper()
	code, out := a.call(http.MethodGet, "/snapshot?interactive_only=1&limit=1&contains="+url.QueryEscape(name), "")
	var snap struct {
		Nodes []snapshotNode `json:"nodes"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(out), &snap) != nil {
		a.t.Fatalf("snapshot %q: %d %s", name, code, out)
	}
	if len(snap.Nodes) == 0 {
		a.t.Fatalf("snapshot has no control named %q", name)
	}
	return snap.Nodes[0].Ref
}

func (a agentClient) eventually(what, expr, want string) {
	a.t.Helper()
	got := ""
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got = a.eval(expr); got == want {
			return
		}
	}
	a.t.Fatalf("%s: page has %q, want %q", what, got, want)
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
	a := agentClient{t: t, base: base, eval: eval}
	call, mustFind, eventually := a.call, a.mustFind, a.eventually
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

const formsFixture = `(() => {
	document.title = 'Order';
	document.body.innerHTML = ` + "`" + `
		<nav>Home Shop Cart</nav>
		<main>
			<h1>Your   order</h1>
			<p>First <b>bold</b> paragraph.</p><p style="display:none">SECRET-NONE</p>
			<p style="visibility:hidden">SECRET-HIDDEN</p>
			<ul><li>One</li><li>Two</li></ul>
			<table><tr><th>Item</th><th>Price</th></tr><tr><td>Shoes</td><td>40</td></tr></table>
			<p>${'Long story. '.repeat(40)}</p>
			<label>Size <select id=size><option value=s>Small</option><option value=l>Large</option><option disabled>Huge</option></select></label>
			<label>Day <input id=day type=date></label>
			<label>Name <input id=name value=old></label>
			<label><input id=gift type=checkbox> Gift</label>
			<label><input type=radio name=ship id=slow checked> Slow</label>
			<label><input type=radio name=ship id=fast> Fast</label>
			<label>Locked <input readonly value=x></label>
			<button id=pay>Pay now</button><button id=dull>Does nothing</button><button id=menu>Menu</button>
			<div id=tip></div>
		</main>` + "`" + `;
	window.__events = [];
	document.getElementById('size').onchange = (e) => window.__events.push('size=' + e.target.value);
	document.getElementById('pay').onclick = () => {
		const d = document.createElement('div');
		d.setAttribute('role', 'alert');
		d.textContent = 'Card declined';
		document.querySelector('main').append(d);
	};
	document.getElementById('menu').onmouseenter = () => { document.getElementById('tip').textContent = 'Menu open'; };
	return 'ok';
})()`

// agentForms covers what makes a page comfortable to work with: reading it as
// text, filling a form in one call, and answers that say what an action did.
func agentForms(t *testing.T, base string, eval func(string) string) {
	a := agentClient{t: t, base: base, eval: eval}
	eval(formsFixture)

	var page pageText
	read := func(query string) pageText {
		t.Helper()
		page = pageText{}
		code, out := a.call(http.MethodGet, "/text"+query, "")
		if code != http.StatusOK || json.Unmarshal([]byte(out), &page) != nil {
			t.Fatalf("text%s: %d %s", query, code, out)
		}
		return page
	}
	want := "# Your order\n\nFirst bold paragraph.\n\n- One\n- Two\n\nItem | Price\nShoes | 40\n\nLong story."
	if read(""); !page.Main || page.Title != "Order" || !strings.HasPrefix(page.Text, want) {
		t.Errorf("text (main %v, title %q):\n%q\nwant it to start with\n%q", page.Main, page.Title, page.Text, want)
	}
	if strings.Contains(page.Text, "SECRET") || strings.Contains(page.Text, "Home Shop") {
		t.Errorf("text holds hidden or navigation text: %q", page.Text)
	}
	if read("?whole=1"); !strings.Contains(page.Text, "Home Shop Cart") || strings.Contains(page.Text, "SECRET") {
		t.Errorf("whole page: %q", page.Text)
	}
	if read("?offset=2&limit=10"); page.Text != "Your order" || page.Total < 400 {
		t.Errorf("part = %q of %d", page.Text, page.Total)
	}
	if read("?find=SHOES"); page.MatchCount != 1 || !strings.Contains(page.Matches[0].Text, "Shoes | 40") {
		t.Errorf("find: %+v", page)
	}

	type filled struct {
		Results []fillResult `json:"results"`
		Report  actionReport `json:"report"`
	}
	fill := func(pairs ...string) filled {
		t.Helper()
		var fields []map[string]string
		for i := 0; i < len(pairs); i += 2 {
			fields = append(fields, map[string]string{"ref": a.mustFind(pairs[i]), "value": pairs[i+1]})
		}
		body, _ := json.Marshal(map[string]any{"fields": fields})
		code, out := a.call(http.MethodPost, "/fill", string(body))
		var res filled
		if code != http.StatusOK || json.Unmarshal([]byte(out), &res) != nil || len(res.Results) != len(fields) {
			t.Fatalf("fill: %d %s", code, out)
		}
		return res
	}
	res := fill("Size", "large", "Day", "2026-12-24", "Name", "Ada", "Gift", "true", "Fast", "yes")
	for _, r := range res.Results {
		if r.Error != "" {
			t.Errorf("fill %s: %s", r.Ref, r.Error)
		}
	}
	if !res.Report.Changed {
		t.Error("filling a form was not reported as a change")
	}
	a.eventually("filled form", `[document.getElementById('size').value, document.getElementById('day').value,
		document.getElementById('name').value, document.getElementById('gift').checked, document.getElementById('fast').checked,
		window.__events].join()`, "l,2026-12-24,Ada,true,true,size=l")
	fill("Gift", "true", "Name", "")
	a.eventually("already ticked, cleared", `document.getElementById('gift').checked + document.getElementById('name').value`, "true")

	// Each failure says why, and does not stop the next field.
	res = fill("Size", "Medium", "Size", "Huge", "Day", "24/12/2026", "Locked", "y", "Gift", "maybe", "Pay now", "x", "Name", "Bo")
	for i, part := range []string{`it has: "Small", "Large"`, "disabled", "YYYY-MM-DD", "read-only", "true or false", "use click", ""} {
		if got := res.Results[i].Error; !strings.Contains(got, part) || (part == "" && got != "") {
			t.Errorf("fill error %d = %q, want %q", i, got, part)
		}
	}
	a.eventually("the field after the failures", `document.getElementById('name').value`, "Bo")

	act := func(path, body string) actionReport {
		t.Helper()
		var rep actionReport
		code, out := a.call(http.MethodPost, path, body)
		if code != http.StatusOK || json.Unmarshal([]byte(out), &rep) != nil {
			t.Fatalf("%s %s: %d %s", path, body, code, out)
		}
		return rep
	}
	ref := func(name string) string { return fmt.Sprintf(`{"ref":%q}`, a.mustFind(name)) }
	// Menu comes last so its hover is not triggered on the way to the others.
	if rep := act("/click", ref("Pay now")); !rep.Changed || len(rep.Appeared) != 1 || rep.Appeared[0] != "Card declined" {
		t.Errorf("click with an error message: %+v", rep)
	}
	if rep := act("/click", ref("Does nothing")); rep.Changed || rep.Appeared != nil {
		t.Errorf("click without effect: %+v", rep)
	}
	if rep := act("/hover", ref("Menu")); !rep.Changed || eval(`document.getElementById('tip').textContent`) != "Menu open" {
		t.Errorf("hover: %+v", rep)
	}
	var at struct{ X, Y int }
	_ = json.Unmarshal([]byte(eval(`(() => { const r = document.getElementById('pay').getBoundingClientRect();
		return JSON.stringify({x: Math.round(r.x + r.width / 2), y: Math.round(r.y + r.height / 2)}); })()`)), &at)
	act("/click", fmt.Sprintf(`{"x":%d,"y":%d}`, at.X, at.Y))
	a.eventually("click at a point", `String(document.querySelectorAll('[role=alert]').length)`, "2")

	// A point read off a shrunk picture lands on the same element.
	code, out := a.call(http.MethodGet, "/screenshot?format=jpeg&max_width=640", "")
	var small struct{ Width, Height int }
	if code != http.StatusOK || json.Unmarshal([]byte(out), &small) != nil || small.Width != 640 {
		t.Fatalf("shrunk picture: %d %.200s", code, out)
	}
	width, _ := strconv.Atoi(eval(`String(innerWidth)`))
	act("/click", fmt.Sprintf(`{"x":%d,"y":%d}`, at.X*small.Width/width, at.Y*small.Width/width))
	a.eventually("click at a point of a shrunk picture", `String(document.querySelectorAll('[role=alert]').length)`, "3")
	if code, _ := a.call(http.MethodGet, "/screenshot?format=jpeg", ""); code != http.StatusOK {
		t.Errorf("full-size picture: %d", code)
	}
	if code, out := a.call(http.MethodPost, "/click", `{"x":5,"y":99999}`); code != http.StatusConflict || !strings.Contains(out, "outside") {
		t.Errorf("point outside the page: %d %s", code, out)
	}
}
