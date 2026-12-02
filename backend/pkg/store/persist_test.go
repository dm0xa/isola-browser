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
