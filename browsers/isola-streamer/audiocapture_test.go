package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// testClock is the supervisor's time source in tests: reconcile decisions must
// not depend on wall-clock sleeps.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// newTestAudioCapture returns a supervisor with a fake spawner (a real `sleep`
// process, so signal handling and Wait are exercised) and knob-controlled
// inputs.
func newTestAudioCapture(t *testing.T) (*audioCapture, *testClock, func() int) {
	t.Helper()
	clock := &testClock{t: time.Unix(1_700_000_000, 0)}
	var (
		mu     sync.Mutex
		starts int
	)
	c := &audioCapture{
		spawn: func() (*exec.Cmd, error) {
			mu.Lock()
			starts++
			mu.Unlock()
			return exec.Command("sleep", "60"), nil
		},
		viewers:    func() int { return 0 },
		enabled:    func() bool { return true },
		now:        clock.now,
		stopGrace:  audioStopGrace,
		restartGap: audioRestartGap,
		termWait:   audioTermWait,
	}
	t.Cleanup(func() {
		c.mu.Lock()
		cmd := c.cmd
		c.mu.Unlock()
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})
	return c, clock, func() int {
		mu.Lock()
		defer mu.Unlock()
		return starts
	}
}

// waitFor polls a supervisor predicate; the process reaper runs in its own
// goroutine, so state changes are asynchronous by design.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (c *audioCapture) isRunning() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cmd != nil
}

func TestAudioCaptureStartsOnlyWhileWatchedAndEnabled(t *testing.T) {
	audioOn.Store(false)
	defer audioOn.Store(false)

	c, _, starts := newTestAudioCapture(t)
	viewers := 0
	c.viewers = func() int { return viewers }

	c.reconcile()
	if got := starts(); got != 0 {
		t.Fatalf("started with no viewer and audio off (starts=%d)", got)
	}

	// Audio on, nobody watching: forwarding would reach no listener.
	audioOn.Store(true)
	c.reconcile()
	if got := starts(); got != 0 {
		t.Fatalf("started with audio on but no viewer (starts=%d)", got)
	}

	viewers = 1
	c.reconcile()
	if got := starts(); got != 1 {
		t.Fatalf("viewer + audio on did not start capture (starts=%d)", got)
	}

	// Idempotent: a second tick must not spawn a second encoder.
	c.reconcile()
	if got := starts(); got != 1 {
		t.Fatalf("reconcile spawned a duplicate capture (starts=%d)", got)
	}
	if !c.isRunning() {
		t.Fatal("capture is not running after start")
	}
}

func TestAudioCaptureStopsAfterGrace(t *testing.T) {
	audioOn.Store(true)
	defer audioOn.Store(false)

	c, clock, _ := newTestAudioCapture(t)
	viewers := 1
	c.viewers = func() int { return viewers }

	c.reconcile()
	if !c.isRunning() {
		t.Fatal("capture did not start for a watched audio session")
	}

	// Audio off: the first tick marks the idle moment, not a kill.
	audioOn.Store(false)
	c.reconcile()
	if !c.isRunning() {
		t.Fatal("capture stopped immediately instead of after the grace period")
	}

	clock.advance(c.stopGrace - time.Millisecond)
	c.reconcile()
	if !c.isRunning() {
		t.Fatal("capture stopped before the grace period expired")
	}

	clock.advance(2 * time.Millisecond)
	c.reconcile()
	waitFor(t, "capture process to exit", func() bool { return !c.isRunning() })
}

func TestAudioCaptureStopsWhenLastViewerLeaves(t *testing.T) {
	audioOn.Store(true)
	defer audioOn.Store(false)

	c, clock, _ := newTestAudioCapture(t)
	viewers := 1
	c.viewers = func() int { return viewers }

	c.reconcile()
	if !c.isRunning() {
		t.Fatal("capture did not start")
	}

	viewers = 0
	c.reconcile()
	clock.advance(c.stopGrace + time.Millisecond)
	c.reconcile()
	waitFor(t, "capture process to exit", func() bool { return !c.isRunning() })
}

func TestAudioCaptureRestartsAfterCrashWithBackoff(t *testing.T) {
	audioOn.Store(true)
	defer audioOn.Store(false)

	c, clock, starts := newTestAudioCapture(t)
	c.viewers = func() int { return 1 }

	c.reconcile()
	c.mu.Lock()
	cmd := c.cmd
	c.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		t.Fatal("capture did not start")
	}

	// Crash, not our stop: the slot clears and the exit time is recorded.
	_ = cmd.Process.Kill()
	waitFor(t, "reaper to clear the crashed process", func() bool { return !c.isRunning() })

	c.reconcile()
	if got := starts(); got != 1 {
		t.Fatalf("restarted inside the backoff window (starts=%d)", got)
	}

	clock.advance(c.restartGap)
	c.reconcile()
	if got := starts(); got != 2 {
		t.Fatalf("did not restart after the backoff window (starts=%d)", got)
	}
}

func TestAudioCaptureUnavailableNeverStarts(t *testing.T) {
	audioOn.Store(true)
	defer audioOn.Store(false)

	c, _, starts := newTestAudioCapture(t)
	c.enabled = func() bool { return false }
	c.viewers = func() int { return 1 }

	c.reconcile()
	if got := starts(); got != 0 {
		t.Fatalf("started capture although audio is unavailable (starts=%d)", got)
	}
}

func TestAudioToggleReportsUnavailable(t *testing.T) {
	audioOn.Store(false)
	defer audioOn.Store(false)

	prev := audioSupervisor
	c, _, _ := newTestAudioCapture(t)
	c.enabled = func() bool { return false }
	audioSupervisor = c
	defer func() { audioSupervisor = prev }()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/audio", strings.NewReader(`{"enabled":true}`))
	audioToggleHandler(rec, req)

	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]bool
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["audio_enabled"] || body["available"] {
		t.Fatalf("unavailable container reported %v", body)
	}
	if audioOn.Load() {
		t.Fatal("audioOn was flipped on a container with no capture")
	}
}

func TestAudioCaptureAvailableReadsContainerEnv(t *testing.T) {
	oldPulse, hadPulse := os.LookupEnv("PULSE_SERVER")
	oldEnabled, hadEnabled := os.LookupEnv("ENABLE_AUDIO")
	defer func() {
		restoreEnv("PULSE_SERVER", oldPulse, hadPulse)
		restoreEnv("ENABLE_AUDIO", oldEnabled, hadEnabled)
	}()

	_ = os.Unsetenv("PULSE_SERVER")
	_ = os.Setenv("ENABLE_AUDIO", "true")
	if audioCaptureAvailable() {
		t.Fatal("available without a PulseAudio sink")
	}

	// ffmpeg is required; the integration image always has it. Only assert the
	// sink/session gates here so the test does not depend on the host PATH.
	_ = os.Setenv("PULSE_SERVER", "unix:/tmp/pulse-socket")
	_ = os.Setenv("ENABLE_AUDIO", "false")
	if audioCaptureAvailable() {
		t.Fatal("available for a session that asked for no audio")
	}
}

func restoreEnv(key, value string, had bool) {
	if had {
		_ = os.Setenv(key, value)
		return
	}
	_ = os.Unsetenv(key)
}
