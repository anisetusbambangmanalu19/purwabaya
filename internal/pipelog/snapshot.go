package pipelog

import (
	"encoding/gob"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

// DefaultSnapshotPath is the default live-pipe snapshot file location.
const DefaultSnapshotPath = "/mnt/nvme/pipelog/snapshot.gob"

// DefaultSnapshotInterval is the default snapshot interval.
const DefaultSnapshotInterval = 60 * time.Second

// Checkpoint writes every currently-live pipe to path — a dump snapshot,
// same pattern as internal/billing/checkpoint.go's Checkpoint: written to
// a temp file in the same directory first, then renamed into place
// atomically, so a write that fails partway through (disk full, etc.)
// never corrupts the previous, still-good snapshot.
func (t *Tracker) Checkpoint(path string) error {
	snapshot := t.LivePipes()

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("pipelog checkpoint: create directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("pipelog checkpoint: create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // no-op once the rename below succeeds

	if err := gob.NewEncoder(tmp).Encode(snapshot); err != nil {
		tmp.Close()
		return fmt.Errorf("pipelog checkpoint: encode: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("pipelog checkpoint: flush %s to disk: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("pipelog checkpoint: close %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("pipelog checkpoint: rename %s -> %s: %w", tmpPath, path, err)
	}
	return nil
}

// StartSnapshotLoop runs Checkpoint on interval in the background. The
// returned stop func shuts the loop down cleanly (e.g. on server
// shutdown); callers that don't need to stop it early can ignore it.
func (t *Tracker) StartSnapshotLoop(interval time.Duration, path string) (stop func()) {
	ticker := time.NewTicker(interval)
	done := make(chan struct{})
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if err := t.Checkpoint(path); err != nil {
					log.Printf("pipelog snapshot error: %v", err)
				}
			}
		}
	}()
	return func() { close(done) }
}

// Restore reads a snapshot from path at startup and replaces the current
// live set with it wholesale. A missing file is a fresh start, not an
// error (os.IsNotExist -> nil) — same tolerant contract as
// billing.Counter.Restore, since this snapshot is a safety net, not the
// source of truth: any pipe still genuinely open will get its SYN logged
// again by the kernel's own log rule regardless.
func (t *Tracker) Restore(path string) error {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("pipelog restore: open %s: %w", path, err)
	}
	defer f.Close()

	dec := gob.NewDecoder(f)
	var pipes []LivePipe
	if err := dec.Decode(&pipes); err != nil {
		return fmt.Errorf("pipelog restore: decode %s: %w", path, err)
	}

	live := make(map[pipeKey]LivePipe, len(pipes))
	for _, p := range pipes {
		live[pipeKey{IPSender: p.IPSender, PublicIP: p.PublicIP, SrcPort: p.SrcPort, DstPort: p.DstPort}] = p
	}

	t.mu.Lock()
	t.live = live
	t.mu.Unlock()
	return nil
}
