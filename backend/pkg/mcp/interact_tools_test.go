package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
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

// The streamer pages and filters; the text must lead to the next page and count
// against the whole tree.
func TestFormatSnapshotPage(t *testing.T) {
	body := []byte(`{"nodes":[{"ref":"e7","role":"link","name":"A"},{"ref":"e8","role":"link","name":"B"}],"total":9}`)
	out, err := formatSnapshot(body, snapshotParams{Offset: 4, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "3 more of 9; continue with offset=6") {
		t.Errorf("page footer:\n%s", out)
	}
	if out, _ = formatSnapshot(body, snapshotParams{Offset: 7, Limit: 2}); strings.Contains(out, "more") {
		t.Errorf("the last page must not promise more:\n%s", out)
	}
	if got := (snapshotParams{InteractiveOnly: true, Contains: " a&b ", Limit: 5000}).path(); got != "/snapshot?contains=a%26b&interactive_only=1&limit=1000" {
		t.Errorf("path = %s", got)
	}
}

func TestDescribeField(t *testing.T) {
	for body, want := range map[string]string{
		`{"field":{"value":"a@b.c","length":5}}`: `; the field now holds "a@b.c" (5 characters)`,
		`{"field":{"hidden":true,"length":7}}`:   "; the password field now holds 7 characters",
		`{"field":null}`:                         "",
		`ok`:                                     "",
	} {
		if got := describeField(typedBody([]byte(body))); got != want {
			t.Errorf("%s: got %q, want %q", body, got, want)
		}
	}
}

// An agent has no viewer attached, so its tool calls are the only activity the
// idle reaper can see.
func TestToolCallsKeepSessionAlive(t *testing.T) {
	streamer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"nodes":[],"total":0}`))
	}))
	defer streamer.Close()
	id := uuid.New()
	svc := newStreamerService(t, id.String(), strings.TrimPrefix(streamer.URL, "http://"))
	ctx := context.Background()

	time.Sleep(60 * time.Millisecond)
	if idle, _ := svc.deps.Store.ListIdleSessions(ctx, 50*time.Millisecond); len(idle) != 1 {
		t.Fatalf("idle sessions before the call = %d, want 1", len(idle))
	}
	if _, _, err := svc.toolSnapshot(ctx, nil, &snapshotParams{SessionID: id.String()}); err != nil {
		t.Fatal(err)
	}
	if idle, _ := svc.deps.Store.ListIdleSessions(ctx, 50*time.Millisecond); len(idle) != 0 {
		t.Fatal("a session an agent just used is still listed as idle")
	}
}
