package main

import (
	"testing"
	"time"
)

// feedAll runs arrivals through the pacer the way pumpFrames does: a frame that
// is early waits for its slot, and one that arrives while another waits replaces it.
func feedAll(p *feedPacer, arrivals []time.Time) []time.Time {
	var fed []time.Time
	for i, at := range arrivals {
		at = at.Add(p.wait(at))
		if i+1 < len(arrivals) && !arrivals[i+1].After(at) {
			continue // replaced before it could be fed
		}
		p.fed(at)
		fed = append(fed, at)
	}
	return fed
}

func TestFeedPacerKeepsEveryFrameOfAJitteryProducer(t *testing.T) {
	const interval = 40 * time.Millisecond
	start := time.Unix(100, 0)
	var arrivals []time.Time
	for i := range 250 { // 25 fps, each frame up to 8 ms early or late
		jitter := time.Duration(i*7%17-8) * time.Millisecond
		arrivals = append(arrivals, start.Add(time.Duration(i)*interval+jitter))
	}
	if fed := feedAll(&feedPacer{interval: interval}, arrivals); len(fed) != len(arrivals) {
		t.Fatalf("fed %d of %d frames", len(fed), len(arrivals))
	}
}

func TestFeedPacerHoldsTheCeiling(t *testing.T) {
	const interval = 40 * time.Millisecond
	start := time.Unix(100, 0)
	var arrivals []time.Time
	for at := time.Duration(0); at < 10*time.Second; at += 7 * time.Millisecond {
		arrivals = append(arrivals, start.Add(at))
	}
	fed := feedAll(&feedPacer{interval: interval}, arrivals)
	if len(fed) > 252 || len(fed) < 240 {
		t.Fatalf("fed %d frames in 10s, want about 250", len(fed))
	}
}

func TestFeedPacerDoesNotBurstAfterAPause(t *testing.T) {
	const interval = 40 * time.Millisecond
	p := feedPacer{interval: interval}
	start := time.Unix(100, 0)
	p.fed(start)
	later := start.Add(time.Minute)
	if w := p.wait(later); w != 0 {
		t.Fatalf("first change after a pause waits %v, want none", w)
	}
	p.fed(later)
	if w := p.wait(later); w < interval/3 {
		t.Fatalf("second frame may follow after %v: the pause was saved up", w)
	}
}
