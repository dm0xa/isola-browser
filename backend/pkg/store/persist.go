package store

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/dm0xa/isola-browser/backend/pkg/models"
)

// Snapshot persistence for single-user deployments: the backend's session
// store and routing cache are in-memory, so every backend restart (redeploy,
// host reboot) wiped all sessions and every open viewer was stuck in a
// reconnect loop against a 401. The sandbox containers themselves keep
// running — only the routing state was lost — so persisting that state to
// disk and restoring it at boot makes viewers reconnect seamlessly.
//
// The snapshot contains control tokens; the file is written 0600 into the
// backend's data volume.

type persistedCacheEntry struct {
	Value  string    `json:"v"`
	Expire time.Time `json:"e,omitempty"` // zero = no expiry
}

type snapshotFile struct {
	Sessions []models.Session               `json:"sessions"`
	Cache    map[string]persistedCacheEntry `json:"cache"`
	SavedAt  time.Time                      `json:"saved_at"`
}

var (
	snapshotMu   sync.Mutex // serializes concurrent snapshot writes
	lastSnapshot []byte     // state of the last write, without SavedAt
)

// WriteSnapshot atomically persists MemStore sessions and MemCache entries.
func WriteSnapshot(path string, ms *MemStore, c *MemCache) error {
	snapshotMu.Lock()
	defer snapshotMu.Unlock()

	snap := snapshotFile{
		Sessions: ms.SnapshotSessions(),
		Cache:    c.SnapshotEntries(),
	}
	sort.Slice(snap.Sessions, func(i, j int) bool {
		return snap.Sessions[i].ID.String() < snap.Sessions[j].ID.String()
	})
	state, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	// The saver ticks every 10s; an idle backend should not rewrite the file.
	if bytes.Equal(state, lastSnapshot) {
		return nil
	}
	snap.SavedAt = time.Now()
	b, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	lastSnapshot = state
	return nil
}

// LoadSnapshot restores sessions (running/provisioning, unexpired) and
// cache entries from a snapshot file. A missing file is not an error.
func LoadSnapshot(path string, ms *MemStore, c *MemCache) error {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var snap snapshotFile
	if err := json.Unmarshal(b, &snap); err != nil {
		return err
	}
	now := time.Now()
	restored := 0
	for _, ps := range snap.Sessions {
		if ps.Status != models.SessionStatusRunning && ps.Status != models.SessionStatusProvisioning {
			continue
		}
		if ps.ExpiresAt != nil && now.After(*ps.ExpiresAt) {
			continue
		}
		ms.RestoreSession(&ps)
		restored++
	}
	cacheRestored := 0
	for k, e := range snap.Cache {
		if !e.Expire.IsZero() && now.After(e.Expire) {
			continue
		}
		// No viewer is connected to a process that just started.
		if strings.HasPrefix(k, "viewer_count:") {
			continue
		}
		c.RestoreEntry(k, e.Value, e.Expire)
		cacheRestored++
	}
	log.Info().Int("sessions", restored).Int("cache_keys", cacheRestored).
		Time("snapshot_at", snap.SavedAt).Msg("snapshot: restored")
	return nil
}

// StartSnapshotSaver periodically writes the snapshot until ctx is done;
// a final snapshot is written on shutdown.
func StartSnapshotSaver(ctx context.Context, path string, ms *MemStore, c *MemCache, interval time.Duration) {
	// 0700: the directory holds sessions.json, which contains control tokens
	// (VULN-26).
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		log.Warn().Err(err).Str("dir", filepath.Dir(path)).Msg("snapshot: no dir, disabled")
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			if err := WriteSnapshot(path, ms, c); err != nil {
				log.Error().Err(err).Msg("snapshot: final write")
			} else {
				log.Info().Str("path", path).Msg("snapshot: final write")
			}
			return
		case <-t.C:
			if err := WriteSnapshot(path, ms, c); err != nil {
				log.Error().Err(err).Msg("snapshot: write")
			}
		}
	}
}
