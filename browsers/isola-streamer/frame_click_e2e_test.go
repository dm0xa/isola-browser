// Real-browser test of clicks in frames from another site that share an address.
// Captcha widgets are built like this: the checkbox and the hidden challenge are
// the same page, told apart by the part after the #. Others sit in a closed shadow root.
//
//	ISOLA_INPUT_E2E=1 go test -run TestSandboxFrameClick -v .
package main

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestSandboxFrameClick(t *testing.T) {
	if os.Getenv(inputE2EEnv) != "1" {
		t.Skipf("set %s=1 to run the frame click test (needs Docker)", inputE2EEnv)
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatalf("docker not on PATH: %v", err)
	}
	s := startRestrictedSandbox(t)
	s.open(t, "http://allowed.test:8080/form")
	mustEval(t, s.page, `
		const frame = (name, address, style) => '<iframe name=' + name + ' src="http://other.test:8080/twin' + address + '" style="position:fixed;border:0;width:200px;height:80px;' + style + '"></iframe>';
		document.body.innerHTML = frame('hidden1', '?v=1#frame=challenge', 'left:0;top:-9999px')
			+ frame('checkbox', '?v=1#frame=checkbox', 'left:0;top:0')
			+ frame('hidden2', '?v=1#frame=other', 'left:0;top:-9999px;visibility:hidden')
			+ frame('same1', '?v=2', 'left:0;top:100px') + frame('same2', '?v=2', 'left:0;top:200px')
			+ '<div id=host style="position:fixed;left:0;top:300px"></div><div style="height:3000px"></div>';
		document.getElementById('host').attachShadow({mode: 'closed'}).innerHTML = frame('shadow', '?v=3', 'left:0;top:300px');
		scrollTo(0, 700);
		'ok'`)
	time.Sleep(time.Second) // the frames load

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(s.base, "http")+"/input", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var want []string
	for _, f := range []struct {
		name string
		y    int
	}{{"checkbox", 40}, {"same1", 140}, {"same2", 240}, {"shadow", 340}, {"same1", 140}, {"checkbox", 40}} {
		for _, typ := range []string{"mousemove", "mousedown", "mouseup"} {
			sendE2EInput(t, conn, inputEvent{Type: typ, Button: "left", X: 50, Y: f.y, ClickCount: 1})
		}
		time.Sleep(500 * time.Millisecond)
		want = append(want, f.name)
	}
	var got []string
	for _, hit := range s.hits(t) {
		if _, name, ok := strings.Cut(hit, "/clicked-"); ok {
			got = append(got, name)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("clicks landed in %v, want %v", got, want)
	}
}
