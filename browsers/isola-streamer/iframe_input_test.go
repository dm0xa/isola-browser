package main

import (
	"testing"
	"time"
)

func TestIframeHitContainsAndLocal(t *testing.T) {
	h := iframeHit{Hit: true, Frame: "F1", L: 16, T: 517, W: 656, H: 369}
	if !h.contains(16, 517) || !h.contains(671, 885) {
		t.Fatal("inside edges must hit")
	}
	if h.contains(672, 517) || h.contains(16, 886) || h.contains(0, 0) {
		t.Fatal("outside the box must miss")
	}
	x, y := h.local(344, 700)
	if x != 328 || y != 183 {
		t.Fatalf("local = %d,%d want 328,183", x, y)
	}
	if (iframeHit{}).contains(10, 10) {
		t.Fatal("empty hit must miss")
	}
}

func TestBoxFromQuad(t *testing.T) {
	h, ok := boxFromQuad("F1", []float64{16, 517, 672, 517, 672, 886, 16, 886})
	if want := (iframeHit{Hit: true, Frame: "F1", L: 16, T: 517, W: 656, H: 369}); !ok || h != want {
		t.Fatalf("box = %+v ok=%v, want %+v", h, ok, want)
	}
	for name, quad := range map[string][]float64{"no quad": nil, "no size": {5, 5, 5, 5, 5, 5, 5, 5}} {
		if _, ok := boxFromQuad("F1", quad); ok {
			t.Errorf("%s must not be a hit", name)
		}
	}
	if _, ok := boxFromQuad("", []float64{0, 0, 9, 0, 9, 9, 0, 9}); ok {
		t.Error("an element that is not a frame must not be a hit")
	}
}

func TestFrameTargetGoesByID(t *testing.T) {
	const address = "https://captcha.example/widget"
	targets := []cdpTarget{
		{ID: "P", Type: "page", URL: "https://shop.example/", WebSocketDebuggerURL: "ws://page"},
		{ID: "F1", Type: "iframe", URL: address + "#frame=challenge", WebSocketDebuggerURL: "ws://challenge"},
		{ID: "F2", Type: "iframe", URL: address + "#frame=checkbox", WebSocketDebuggerURL: "ws://checkbox"},
	}
	if got, ok := frameTarget(targets, "F2"); !ok || got.WebSocketDebuggerURL != "ws://checkbox" {
		t.Fatalf("got %+v ok=%v", got, ok)
	}
	for _, id := range []string{"P", "F3"} {
		if _, ok := frameTarget(targets, id); ok {
			t.Errorf("%s has no frame target of its own", id)
		}
	}
}

func TestIframeRoutePlan(t *testing.T) {
	now := time.Now()
	hit := iframeHit{Hit: true, Frame: "F1", L: 10, T: 10, W: 100, H: 50}
	fresh := now.Add(-100 * time.Millisecond)
	stale := now.Add(-time.Second)
	probed := now.Add(-10 * time.Millisecond)

	if got := iframeRoutePlan(now, hit, fresh, probed, false, "mousemove", 20, 20); got != planCached {
		t.Fatalf("fresh box: got %v want cached", got)
	}
	if got := iframeRoutePlan(now, hit, fresh, probed, false, "mousemove", 0, 0); got != planParent {
		t.Fatalf("outside, just probed: got %v want parent", got)
	}
	if got := iframeRoutePlan(now, hit, stale, now.Add(-time.Second), false, "mousemove", 20, 20); got != planProbe {
		t.Fatalf("stale box: got %v want probe", got)
	}
	if got := iframeRoutePlan(now, hit, fresh, probed, true, "mousemove", 0, 0); got != planCached {
		t.Fatalf("drag outside the box must stay on the frame")
	}
	if got := iframeRoutePlan(now, hit, fresh, probed, false, "mouseup", 20, 20); got != planParent {
		t.Fatalf("release without a press must stay on the parent")
	}
	if got := iframeRoutePlan(now, hit, fresh, probed, true, "mouseup", 0, 0); got != planCached {
		t.Fatalf("release of a frame press must stay on the frame")
	}
	if got := iframeRoutePlan(now, hit, fresh, probed, false, "mousedown", 20, 20); got != planCached {
		t.Fatalf("press inside a fresh box: got %v want cached", got)
	}
	if got := iframeRoutePlan(now, hit, fresh, probed, false, "mousedown", 0, 0); got != planProbe {
		t.Fatalf("press outside must probe even just after a probe")
	}
}

func TestMouseButtonParamsCarriesClickCount(t *testing.T) {
	t.Parallel()
	params := mouseButtonParams("mousePressed", "left", 10, 20, 2)
	if got, _ := params["clickCount"].(int); got != 2 {
		t.Fatalf("clickCount = %v, want 2", params["clickCount"])
	}
	// A streamer client that predates click_count must still produce a click.
	params = mouseButtonParams("mouseReleased", "left", 10, 20, 0)
	if got, _ := params["clickCount"].(int); got != 1 {
		t.Fatalf("default clickCount = %v, want 1", params["clickCount"])
	}
}
