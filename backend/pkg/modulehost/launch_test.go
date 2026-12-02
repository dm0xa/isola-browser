package modulehost

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newScriptModule(t *testing.T, script string) *Module {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mod.sh"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	sockDir, err := createSocketDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	return &Module{
		man:    Manifest{Module: "scripted", Backend: BackendSpec{Bin: "mod.sh"}},
		dir:    dir,
		socket: filepath.Join(sockDir, "m.sock"),
	}
}

// A module that crashes on start fails right away instead of after readyTimeout.
func TestLaunchFailsFastWhenProcessExits(t *testing.T) {
	old := readyTimeout
	readyTimeout = time.Minute
	defer func() { readyTimeout = old }()

	m := newScriptModule(t, "exit 3\n")
	start := time.Now()
	err := m.launch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "exited before ready") {
		t.Fatalf("launch error = %v, want exited before ready", err)
	}
	if time.Since(start) > 30*time.Second {
		t.Fatalf("launch took %s; an exited process must not wait for readyTimeout", time.Since(start))
	}
	if st := m.statusSnapshot(); st.Running || !strings.Contains(st.LastError, "exit status 3") {
		t.Fatalf("status = %+v", st)
	}
}

// A module that never answers is killed at the deadline, and status calls
// are not blocked while launch waits.
func TestLaunchTimesOutAndDoesNotHoldLock(t *testing.T) {
	old := readyTimeout
	readyTimeout = 2 * time.Second
	defer func() { readyTimeout = old }()

	m := newScriptModule(t, "exec sleep 60\n")
	done := make(chan error, 1)
	go func() { done <- m.launch(context.Background()) }()

	statusDone := make(chan struct{})
	go func() { m.statusSnapshot(); close(statusDone) }()
	select {
	case <-statusDone:
	case <-time.After(time.Second):
		t.Fatal("statusSnapshot blocked while launch waited for readiness")
	}

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "did not become ready") {
			t.Fatalf("launch error = %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("launch did not give up at readyTimeout")
	}
	if m.statusSnapshot().Running {
		t.Fatal("timed-out module still marked running")
	}
}
