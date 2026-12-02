package main

import (
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Audio capture supervisor.
//
// PulseAudio starts with the container (an idle null sink with no reader
// measured 0.00% CPU), so the page always has an output device and the
// viewer's audio toggle works whenever it is pressed. The Opus bridge —
// ffmpeg reading the sink monitor and shipping RTP to :5006 — is the part that
// costs (2.8-3.2% of a core, measured), so it is spawned on demand: only while
// a viewer is attached with audio enabled, and torn down when the toggle goes
// off or the last viewer leaves. A warm-pool container therefore idles with
// the streamer's own ~0.5% instead of a permanently running encoder.

const (
	audioStopGrace  = 3 * time.Second
	audioRestartGap = 3 * time.Second
	audioTermWait   = 3 * time.Second

	// audioFFmpegLog receives ffmpeg's stderr, truncated on every start so the
	// file describes the current run instead of accumulating across restarts.
	audioFFmpegLog = "/tmp/audio-ffmpeg.err"
)

// audioSupervisor is the process-wide capture supervisor, started in main.
var audioSupervisor *audioCapture

// audioCapture owns at most one ffmpeg process. Every field is guarded by mu:
// reconcile runs from the supervisor goroutine, /audio kicks it from a request
// goroutine, and watch clears it from the process reaper.
type audioCapture struct {
	mu        sync.Mutex
	cmd       *exec.Cmd
	stopping  bool // the exit in flight is ours, not a crash
	idleSince time.Time
	lastExit  time.Time
	starts    int

	spawn   func() (*exec.Cmd, error)
	viewers func() int
	enabled func() bool
	now     func() time.Time

	stopGrace  time.Duration
	restartGap time.Duration
	termWait   time.Duration
}

func newAudioCapture() *audioCapture {
	return &audioCapture{
		spawn:   spawnAudioFFmpeg,
		viewers: func() int { _, v := activeHubStats(); return v },
		enabled: audioCaptureAvailable,
		now:     time.Now,

		stopGrace:  audioStopGrace,
		restartGap: audioRestartGap,
		termWait:   audioTermWait,
	}
}

// audioCaptureAvailable reports whether this container can capture page audio
// at all. The entrypoint starts PulseAudio only when the deployment allows
// audio (ISOLA_AUDIO) and the session asked for it (ENABLE_AUDIO), and exports
// PULSE_SERVER only once the daemon answered — so its absence is the honest
// signal, not a flag that the daemon ignored.
func audioCaptureAvailable() bool {
	if os.Getenv("PULSE_SERVER") == "" {
		return false
	}
	switch strings.ToLower(os.Getenv("ENABLE_AUDIO")) {
	case "0", "false":
		return false
	}
	_, err := exec.LookPath("ffmpeg")
	return err == nil
}

// spawnAudioFFmpeg builds the monitor → Opus RTP bridge. The arguments are the
// same ones the entrypoint used when it owned this pipeline; the streamer
// inherits PULSE_SERVER/PULSE_COOKIE from it.
func spawnAudioFFmpeg() (*exec.Cmd, error) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path,
		"-loglevel", "warning",
		"-f", "pulse", "-i", "browser_out.monitor",
		"-c:a", "libopus", "-application", "lowdelay",
		"-frame_duration", "20", "-b:a", "32k",
		"-packet_loss", "10", "-fec", "on",
		"-ar", "48000", "-ac", "2",
		"-f", "rtp", "udp://127.0.0.1:5006",
	)
	if f, ferr := os.OpenFile(audioFFmpegLog, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644); ferr == nil {
		cmd.Stderr = f
	}
	return cmd, nil
}

// reconcile drives the process towards "running iff wanted". It is idempotent
// and cheap: the supervisor calls it every tick, and every state-changing
// request calls it too.
func (c *audioCapture) reconcile() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	want := c.enabled() && audioOn.Load() && c.viewers() > 0

	if c.cmd != nil {
		if c.stopping {
			return
		}
		if want {
			c.idleSince = time.Time{}
			return
		}
		if c.idleSince.IsZero() {
			// Grace, not an immediate kill: a viewer reloading or a toggle
			// flick restarts the bridge otherwise, and every restart costs the
			// first packet's latency.
			c.idleSince = now
			return
		}
		if now.Sub(c.idleSince) >= c.stopGrace {
			c.stopLocked()
		}
		return
	}
	if !want {
		return
	}
	// A crash-looping bridge (PulseAudio down, socket gone) must not spin:
	// space restarts out by restartGap.
	if !c.lastExit.IsZero() && now.Sub(c.lastExit) < c.restartGap {
		return
	}
	c.startLocked(now)
}

func (c *audioCapture) startLocked(now time.Time) {
	cmd, err := c.spawn()
	if err != nil {
		log.Printf("audio: capture disabled: %v", err)
		c.lastExit = now
		return
	}
	if err := cmd.Start(); err != nil {
		log.Printf("audio: capture start: %v", err)
		c.lastExit = now
		return
	}
	c.cmd = cmd
	c.stopping = false
	c.idleSince = time.Time{}
	c.starts++
	log.Printf("audio: capture started pid=%d", cmd.Process.Pid)
	go c.watch(cmd)
}

func (c *audioCapture) stopLocked() {
	cmd := c.cmd
	if cmd == nil || cmd.Process == nil {
		return
	}
	c.idleSince = time.Time{}
	c.stopping = true
	log.Printf("audio: capture stopping pid=%d", cmd.Process.Pid)
	_ = cmd.Process.Signal(os.Interrupt)
	// ffmpeg exits on SIGINT in milliseconds; the kill is the backstop for a
	// wedged process (a dead PulseAudio connection can block it).
	go func(proc *os.Process, wait time.Duration) {
		time.Sleep(wait)
		_ = proc.Kill()
	}(cmd.Process, c.termWait)
}

// watch reaps the process and clears the slot so the next reconcile can start
// a fresh one. It runs for every start, including the ones stopLocked ends.
func (c *audioCapture) watch(cmd *exec.Cmd) {
	err := cmd.Wait()
	c.mu.Lock()
	expected := c.stopping
	if c.cmd == cmd {
		c.cmd = nil
		c.stopping = false
		// A deliberate stop needs no backoff: toggling audio off and on again
		// must not wait out the crash-restart spacing. Only an unexpected exit
		// does.
		if !expected {
			c.lastExit = c.now()
		}
	}
	c.mu.Unlock()
	switch {
	case expected:
		log.Printf("audio: capture stopped")
	case err != nil:
		log.Printf("audio: capture exited: %v", err)
	default:
		log.Printf("audio: capture exited")
	}
}

// Kick reacts to a state change now instead of at the next tick. Called by the
// /audio toggle so the first packet trails the click by a start, not a second.
func (c *audioCapture) Kick() {
	go c.reconcile()
}

// runEvery is the supervisor loop; it never returns.
func (c *audioCapture) runEvery(d time.Duration) {
	for {
		c.reconcile()
		time.Sleep(d)
	}
}
