package orchestrator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dm0xa/isola-browser/backend/pkg/models"
	"github.com/dm0xa/isola-browser/backend/pkg/store"
)

// A DELETE and a reaper finalizing one session must run its teardown once.
func TestFinalizeRunningSessionRunsOnce(t *testing.T) {
	stubDockerCounting(t, "exit 0\n")
	ms := store.NewMemStore()
	defer ms.Close()
	cache := store.NewMemCache()
	defer cache.Close()
	id := seedRestored(t, ms, models.SessionStatusRunning, "033214aab4ab")
	sess, _ := ms.GetSession(context.Background(), id)

	o, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	var cleanups atomic.Int32
	release := make(chan struct{})
	o.SetPreStopHook(func(context.Context, string) { <-release })
	o.SetSessionCleanup(func(context.Context, *models.Session) { cleanups.Add(1) })

	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := *sess
			o.FinalizeRunningSession(context.Background(), ms, cache, &s)
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()

	// A caller with a stale copy, after the teardown finished.
	s := *sess
	o.FinalizeRunningSession(context.Background(), ms, cache, &s)

	if got := cleanups.Load(); got != 1 {
		t.Fatalf("cleanup ran %d times, want 1", got)
	}
}

// Containers run without --rm so a crash keeps its logs; teardown must remove them.
func TestTerminateSessionRemovesContainer(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	stubDockerCounting(t, "echo \"$1\" >> '"+argsFile+"'\nexit 0\n")

	o, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	if err := o.TerminateSession(context.Background(), "033214aab4ab"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(argsFile)
	if got := strings.Fields(string(b)); strings.Join(got, ",") != "stop,rm" {
		t.Fatalf("docker calls = %v, want stop then rm", got)
	}
}

// Sessions that expire together must not queue behind each other's teardown.
func TestReaperFinalizesExpiredSessionsTogether(t *testing.T) {
	stubDocker(t, "exit 0\n")
	ms := store.NewMemStore()
	defer ms.Close()
	cache := store.NewMemCache()
	defer cache.Close()
	past := time.Now().Add(-time.Minute)
	for i := 0; i < 3; i++ {
		ms.RestoreSession(&models.Session{ID: uuid.New(), Status: models.SessionStatusRunning, ContainerID: "c", ExpiresAt: &past})
	}

	o, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	inTeardown := make(chan struct{}, 3)
	release := make(chan struct{})
	o.SetPreStopHook(func(context.Context, string) { inTeardown <- struct{}{}; <-release })

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); o.StartReaper(ctx, ms, cache, 10*time.Millisecond) }()
	defer func() { close(release); cancel(); <-stopped }()

	for i := 0; i < 3; i++ {
		select {
		case <-inTeardown:
		case <-time.After(3 * time.Second):
			t.Fatalf("only %d of 3 expired sessions entered teardown", i)
		}
	}
}
