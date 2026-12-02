package wsproxy

import (
	"testing"
	"time"
)

func TestNoteDeniedThrottlesPerSessionAndHost(t *testing.T) {
	p := &Proxy{}
	t0 := time.Unix(1000, 0)

	if ok, _ := p.noteDenied("s1", "[::1]:5000", t0); !ok {
		t.Fatal("first denial must be logged")
	}
	for i := 1; i <= 59; i++ {
		// A new source port each retry is still the same client.
		if ok, _ := p.noteDenied("s1", "[::1]:"+string(rune('0'+i%10))+"001", t0.Add(time.Duration(i)*time.Second)); ok {
			t.Fatalf("retry %d inside the minute was logged", i)
		}
	}
	if ok, _ := p.noteDenied("s2", "[::1]:5000", t0.Add(time.Second)); !ok {
		t.Fatal("another session must log independently")
	}
	ok, skipped := p.noteDenied("s1", "[::1]:5000", t0.Add(61*time.Second))
	if !ok || skipped != 59 {
		t.Fatalf("after a minute: logged=%v skipped=%d, want true 59", ok, skipped)
	}

	p.pruneDenied(t0.Add(10 * time.Minute))
	n := 0
	p.denied.Range(func(any, any) bool { n++; return true })
	if n != 0 {
		t.Fatalf("%d stale entries left after prune", n)
	}
}
