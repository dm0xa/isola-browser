// Real-browser test of the lock on password fields. Which field has the focus,
// across shadow roots and frames, is something only a real page can answer.
//
//	ISOLA_INPUT_E2E=1 go test -run TestSandboxPasswordGuard -v .
package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestSandboxPasswordGuard(t *testing.T) {
	if os.Getenv(inputE2EEnv) != "1" {
		t.Skipf("set %s=1 to run the password guard test (needs Docker)", inputE2EEnv)
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatalf("docker not on PATH: %v", err)
	}
	s := startRestrictedSandbox(t)
	s.open(t, "http://allowed.test:8080/form")
	mustEval(t, s.page, `
		document.body.innerHTML = '<input id=text><input id=pw type=password><input id=card autocomplete="cc-number"><div id=host></div><iframe id=same srcdoc="<input id=pw type=password><input id=text>"></iframe>'
			+ '<iframe id=other src="http://other.test:8080/fields" style="position:fixed;left:0;top:300px;width:600px;height:120px;border:0"></iframe>';
		document.getElementById('host').attachShadow({mode: 'open'}).innerHTML = '<input id=pw type=password>';
		'ok'`)
	time.Sleep(time.Second) // the frames load

	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(s.base, "http")+"/input?guard=password", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if got := resp.Header.Get("X-Isola-Guard"); got != "password" {
		t.Fatalf("X-Isola-Guard = %q", got)
	}
	refused := make(chan struct{}, 64)
	go func() {
		for {
			var msg struct{ Type string }
			if conn.ReadJSON(&msg) != nil {
				return
			}
			if msg.Type == "input_refused" {
				refused <- struct{}{}
			}
		}
	}()

	for _, field := range []struct {
		name, find string
		locked     bool
	}{
		{"text", `document.getElementById('text')`, false},
		{"password", `document.getElementById('pw')`, true},
		{"card", `document.getElementById('card')`, true},
		{"password in a shadow root", `document.getElementById('host').shadowRoot.getElementById('pw')`, true},
		{"password in a frame", `document.getElementById('same').contentDocument.getElementById('pw')`, true},
		{"text in a frame", `document.getElementById('same').contentDocument.getElementById('text')`, false},
	} {
		for _, ev := range []inputEvent{{Type: "type", Text: "a"}, {Type: "chord", Combo: "b"}, {Type: "clipboard_set", Text: "c"}} {
			mustEval(t, s.page, `window.probe = `+field.find+`; probe.value = ''; probe.ownerDocument.defaultView.focus(); probe.focus(); 'ok'`)
			sendE2EInput(t, conn, ev)
			if field.locked {
				select {
				case <-refused:
				case <-time.After(3 * time.Second):
					t.Errorf("%s: %s was not refused", field.name, ev.Type)
				}
				if got := mustEval(t, s.page, `probe.value`); got != "" {
					t.Errorf("%s: %s got through: %q", field.name, ev.Type, got)
				}
				continue
			}
			want := map[string]string{"type": "a", "chord": "b", "clipboard_set": "c"}[ev.Type]
			got := ""
			for deadline := time.Now().Add(3 * time.Second); got != want && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
				got = mustEval(t, s.page, `probe.value`)
			}
			if got != want {
				t.Errorf("%s: %s = %q, want %q", field.name, ev.Type, got, want)
			}
		}
	}

	// A frame from another site has its own renderer. Pressing in it sends the keys
	// there, so that is where the lock has to look. The fields are 300 px apart.
	press := func(x int) {
		for _, typ := range []string{"mousedown", "mouseup"} {
			sendE2EInput(t, conn, inputEvent{Type: typ, Button: "left", X: x, Y: 330, ClickCount: 1})
		}
		time.Sleep(300 * time.Millisecond)
		sendE2EInput(t, conn, inputEvent{Type: "type", Text: "z"})
	}
	for len(refused) > 0 {
		<-refused
	}
	press(400)
	select {
	case <-refused:
	case <-time.After(3 * time.Second):
		t.Error("a password field in another site's frame is not locked")
	}
	press(100)
	time.Sleep(time.Second)
	select {
	case <-refused:
		t.Error("a text field in another site's frame is locked")
	default:
	}
	if got := strings.Join(s.hits(t), " "); !strings.Contains(got, "/typed-text") || strings.Contains(got, "/typed-pw") {
		t.Errorf("the frame saw %q, want typing in the text field only", got)
	}
}
