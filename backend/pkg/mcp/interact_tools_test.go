package mcp

import (
	"strings"
	"testing"
)

const snapFixture = `{"nodes":[
{"ref":"e1","role":"RootWebArea","name":"Shop","x":0,"y":0,"w":1280,"h":720},
{"ref":"e2","role":"heading","name":"Results","x":0,"y":0,"w":1,"h":1},
{"ref":"e3","role":"searchbox","name":"Search","value":"shoes","x":0,"y":0,"w":1,"h":1},
{"ref":"e4","role":"link","name":"Red shoes","x":0,"y":0,"w":1,"h":1},
{"ref":"e5","role":"button","name":"Add to cart","x":0,"y":0,"w":1,"h":1}]}`

func TestFormatSnapshot(t *testing.T) {
	out, err := formatSnapshot([]byte(snapFixture), snapshotParams{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `e3 searchbox "Search" value="shoes"`) || strings.Contains(out, `"x"`) {
		t.Fatalf("text form:\n%s", out)
	}
	if len(out) >= len(snapFixture)/2 {
		t.Fatalf("text form is %d bytes for %d bytes of JSON; it should be far smaller", len(out), len(snapFixture))
	}

	out, _ = formatSnapshot([]byte(snapFixture), snapshotParams{InteractiveOnly: true})
	if strings.Contains(out, "heading") || strings.Contains(out, "RootWebArea") || strings.Count(out, "\n") != 3 {
		t.Fatalf("interactive_only:\n%s", out)
	}

	out, _ = formatSnapshot([]byte(snapFixture), snapshotParams{Contains: "SHOES"})
	if strings.Count(out, "\n") != 2 {
		t.Fatalf("contains is case-insensitive over name and value:\n%s", out)
	}

	out, _ = formatSnapshot([]byte(snapFixture), snapshotParams{Limit: 2})
	if !strings.Contains(out, "... 3 more") {
		t.Fatalf("limit must say how many were left out:\n%s", out)
	}

	out, _ = formatSnapshot([]byte(snapFixture), snapshotParams{Contains: "nothing like this"})
	if !strings.Contains(out, "no matching elements") {
		t.Fatalf("empty result must say so:\n%s", out)
	}
}

func TestScrollDelta(t *testing.T) {
	for _, tc := range []struct {
		dir            string
		amount, dx, dy int
	}{{"", 0, 0, 600}, {"up", 200, 0, -200}, {"right", 0, 600, 0}, {"LEFT", 50, -50, 0}} {
		dx, dy, err := scrollDelta(tc.dir, tc.amount)
		if err != nil || dx != tc.dx || dy != tc.dy {
			t.Errorf("%q %d: got %d,%d %v", tc.dir, tc.amount, dx, dy, err)
		}
	}
	if _, _, err := scrollDelta("sideways", 0); err == nil {
		t.Error("an unknown direction must be rejected")
	}
}
