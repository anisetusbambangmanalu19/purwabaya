package billing

import (
	"encoding/gob"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

// DefaultCheckpointPath is the default billing checkpoint file location
// (dev plan §3.3).
const DefaultCheckpointPath = "/mnt/nvme/billing/checkpoint.gob"

// DefaultCheckpointInterval is the default checkpoint interval.
const DefaultCheckpointInterval = 60 * time.Second

// Checkpoint menulis snapshot seluruh data ke path (dev plan §3.1).
// Sifatnya dump snapshot — memory tidak di-flush setelah checkpoint.
// Ditulis ke file sementara di direktori yang sama dulu, baru di-rename
// secara atomic ke path aslinya — jadi kalau penulisan gagal di tengah
// jalan (disk penuh, dll), checkpoint yang lama (kalau ada) tetap utuh,
// nggak ke-overwrite jadi setengah/korup. Direktorinya dibikin otomatis
// kalau belum ada (os.MkdirAll) — sebelumnya fresh deployment yang belum
// punya --checkpoint-path's directory akan gagal terus tiap tick tanpa
// pernah kesimpen sama sekali, cuma ke-log tanpa ada yang sadar.
func (c *Counter) Checkpoint(path string) error {
	c.mu.RLock()
	snapshot := make([]EgressRecord, len(c.data))
	copy(snapshot, c.data)
	c.mu.RUnlock()

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("checkpoint: create directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("checkpoint: create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // no-op once the rename below succeeds

	if err := gob.NewEncoder(tmp).Encode(snapshot); err != nil {
		tmp.Close()
		return fmt.Errorf("checkpoint: encode: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("checkpoint: flush %s to disk: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("checkpoint: close %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("checkpoint: rename %s -> %s: %w", tmpPath, path, err)
	}
	return nil
}

// StartCheckpointLoop menjalankan Checkpoint secara berkala (dev plan §3.2).
// The returned stop func shuts the loop down cleanly (e.g. on server
// shutdown); callers that don't need to stop it early can ignore it.
func (c *Counter) StartCheckpointLoop(interval time.Duration, path string) (stop func()) {
	return startTickerLoop(interval, func() {
		if err := c.Checkpoint(path); err != nil {
			log.Printf("checkpoint error: %v", err)
		}
	})
}

// Restore membaca checkpoint dari path saat startup (dev plan §3.4). A
// corrupt/unreadable file is returned as an error rather than swallowed —
// callers should treat this as non-fatal (log and continue with an empty
// ledger) since the checkpoint is a safety net, not the source of truth
// (dev plan §3: "bukan mekanisme transaksional").
func (c *Counter) Restore(path string) error {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil // fresh start, tidak ada checkpoint sebelumnya (file maupun direktorinya)
	}
	if err != nil {
		return fmt.Errorf("restore: open %s: %w", path, err)
	}
	defer f.Close()

	dec := gob.NewDecoder(f)
	var records []EgressRecord
	if err := dec.Decode(&records); err != nil {
		return fmt.Errorf("restore: decode %s: %w", path, err)
	}

	c.mu.Lock()
	c.data = records
	c.mu.Unlock()
	return nil
}
