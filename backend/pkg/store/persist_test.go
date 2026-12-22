package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dm0xa/isola-browser/backend/pkg/models"
)

func TestWriteSnapshotSkipsUnchangedState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	ms := NewMemStore()
	defer ms.Close()
	c := NewMemCache()
	defer c.Close()
	for i := 0; i < 5; i++ {
		ms.RestoreSession(&models.Session{ID: uuid.New(), Status: models.SessionStatusRunning})
	}

	if err := WriteSnapshot(path, ms, c); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := WriteSnapshot(path, ms, c); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unchanged state was written again")
	}

	if err := c.Set(context.Background(), "k", "v", time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := WriteSnapshot(path, ms, c); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("changed state was not written: %v", err)
	}
}

// Viewer connections do not survive a restart, so neither may their count.
func TestLoadSnapshotDropsViewerCounts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.json")
	ms := NewMemStore()
	defer ms.Close()
	c := NewMemCache()
	defer c.Close()
	ctx := context.Background()
	c.Incr(ctx, "viewer_count:abc")
	c.Set(ctx, "session:abc", "127.0.0.1:5900", 0)
	if err := WriteSnapshot(path, ms, c); err != nil {
		t.Fatal(err)
	}

	restored := NewMemCache()
	defer restored.Close()
	if err := LoadSnapshot(path, ms, restored); err != nil {
		t.Fatal(err)
	}
	if v, err := restored.Get(ctx, "viewer_count:abc"); err == nil {
		t.Errorf("viewer count %q was restored", v)
	}
	if _, err := restored.Get(ctx, "session:abc"); err != nil {
		t.Errorf("session address was not restored: %v", err)
	}
}
