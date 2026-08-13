package billing

import (
	"encoding/gob"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"equnix.asia/purwabaya/internal/nftx"
)

// DefaultCheckpointPath is the default billing checkpoint file location
// (dev plan §3.3).
const DefaultCheckpointPath = "/mnt/nvme/billing/checkpoint.gob"

// DefaultCheckpointInterval is the default checkpoint interval. A
// checkpoint tick is also when each assignment's egress counter gets
// flushed (unconditionally — see Counter.Checkpoint) — this is the
// period length billing operates on, not just a background-loop cadence.
const DefaultCheckpointInterval = time.Minute

// CheckpointEntry is one point-in-time dump of the whole ledger, as
// appended to the checkpoint log every --checkpoint-interval tick.
// Timestamp is when this snapshot was taken — distinct from each
// EgressRecord's own Timestamp, which is "last updated", not "when this
// checkpoint was written".
type CheckpointEntry struct {
	Timestamp int64
	Records   []EgressRecord
}

// CheckpointLog is an append-only gob sink for CheckpointEntry snapshots
// — every tick adds a new entry rather than replacing the last one, so
// the file accumulates a history of what the ledger looked like at each
// checkpoint. Not safe for concurrent Append calls from multiple
// goroutines — the checkpoint ticker loop is the only intended caller.
type CheckpointLog struct {
	f   *os.File
	enc *gob.Encoder
}

// OpenCheckpointLog opens (creating it, and its parent directory if
// missing, if needed) an append-only file at path and wraps it in a
// single long-lived gob.Encoder. gob's encoder writes type info once per
// stream and each subsequent Encode call is self-delimiting, so a reader
// just loops Decode until EOF — no manual framing needed on either side.
func OpenCheckpointLog(path string) (*CheckpointLog, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("checkpoint: create directory for %s: %w", path, err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return nil, fmt.Errorf("checkpoint: open %s: %w", path, err)
	}
	return &CheckpointLog{f: f, enc: gob.NewEncoder(f)}, nil
}

// Append encodes entry and writes it to the log.
func (l *CheckpointLog) Append(entry CheckpointEntry) error {
	if err := l.enc.Encode(entry); err != nil {
		return fmt.Errorf("checkpoint: append: %w", err)
	}
	return nil
}

// Close closes the underlying file.
func (l *CheckpointLog) Close() error {
	return l.f.Close()
}

// Checkpoint collects a fresh snapshot of the live nftables egress
// counters into the ledger (CollectEgress), appends that snapshot to
// ckLog (dev plan §3.1, since extended to append-only — see
// CheckpointLog), then flushes every counter in the filter table to zero
// in one command (nftx.ResetAllCounters) rather than resetting each
// assignment's counter individually — a deliberate, explicitly-accepted
// change that also resets the unrelated per-IP ingress counter
// internal/counter reads (see ResetAllCounters's doc comment for the
// full tradeoff). This turns BytesEgress from a lifetime running total
// into "egress since the last checkpoint" — each CheckpointEntry now
// represents one period's worth of traffic, not a growing cumulative
// figure, so a full history lives in the append-only log rather than a
// single ever-growing number.
//
// Collection used to run on its own separate --counter-interval ticker
// (StartEgressCollectLoop); that's gone now — collection only ever
// happens as the first step of a checkpoint, on --checkpoint-interval
// alone.
func (c *Counter) Checkpoint(ckLog *CheckpointLog) error {
	if err := c.CollectEgress(); err != nil {
		return fmt.Errorf("checkpoint: collect egress: %w", err)
	}

	c.mu.RLock()
	snapshot := make([]EgressRecord, len(c.data))
	copy(snapshot, c.data)
	c.mu.RUnlock()

	if err := nftx.ResetAllCounters(); err != nil {
		log.Printf("checkpoint: reset counters: %v", err)
	}

	entry := CheckpointEntry{Timestamp: time.Now().Unix(), Records: snapshot}
	if err := ckLog.Append(entry); err != nil {
		return err
	}

	return nil
}

// StartCheckpointLoop menjalankan Checkpoint secara berkala (dev plan §3.2).
// The returned stop func shuts the loop down cleanly (e.g. on server
// shutdown); callers that don't need to stop it early can ignore it.
func (c *Counter) StartCheckpointLoop(interval time.Duration, ckLog *CheckpointLog) (stop func()) {
	return startTickerLoop(interval, func() {
		if err := c.Checkpoint(ckLog); err != nil {
			log.Printf("checkpoint error: %v", err)
		}
	})
}

// Restore membaca checkpoint dari path saat startup (dev plan §3.4).
// Since the file is now an append-only history of CheckpointEntry
// snapshots (see CheckpointLog), this reads every entry and keeps the
// last one — the most recent snapshot wins; each entry is already a
// complete point-in-time dump, not a delta, so there's nothing to merge
// across entries. A corrupt/unreadable file is returned as an error
// rather than swallowed — callers should treat this as non-fatal (log
// and continue with an empty ledger) since the checkpoint is a safety
// net, not the source of truth (dev plan §3: "bukan mekanisme
// transaksional").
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
	var last CheckpointEntry
	found := false
	for {
		var entry CheckpointEntry
		if err := dec.Decode(&entry); err != nil {
			if err == io.EOF {
				break
			}
			return fmt.Errorf("restore: decode %s: %w", path, err)
		}
		last = entry
		found = true
	}
	if !found {
		return nil // empty file, treat like a fresh start
	}

	c.mu.Lock()
	c.data = last.Records
	c.mu.Unlock()
	return nil
}
