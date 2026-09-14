// Package billing implements purwabaya's per-user egress accounting (dev
// plan §1): an in-memory ledger of egress bytes for the current period.
// "Current period" since Counter.Checkpoint resets each assignment's
// kernel counter back to zero right after snapshotting it — BytesEgress
// is egress since the last checkpoint, not a lifetime running total; the
// full history lives across entries in the append-only checkpoint log
// (see checkpoint.go's CheckpointLog), not in this in-memory ledger.
package billing

import (
	"sync"
	"time"
)

// EgressRecord merepresentasikan total akumulasi egress satu user untuk
// periode berjalan (sejak checkpoint terakhir — lihat Counter.Checkpoint).
// BytesEgress is the total across every assignment that user currently
// owns (one user can have several simultaneous assignments, e.g. one IP
// plus a few port mappings, each with its own independent kernel
// counter) — Assignments just lists which public ip[:port](s) that total
// came from, an identity breakdown only (no per-assignment byte amount
// or internal ID kept here).
type EgressRecord struct {
	UserID      int32              // dikirim oleh caller saat assign
	BytesEgress uint64             // total egress semua assignment milik user ini, sejak checkpoint terakhir (bukan lifetime total)
	Assignments []AssignmentEgress // ip+port assignment mana aja yang nyumbang ke BytesEgress
}

// AssignmentEgress identifies one assignment (by its public ip+port)
// that contributed to its owning EgressRecord's BytesEgress total.
type AssignmentEgress struct {
	PublicIP   string // public IP assignment ini
	PublicPort int    // 0 untuk host-block/host-passthru (seluruh IP, bukan port tertentu); port publik untuk assignment tipe port
}

// Counter menyimpan seluruh EgressRecord di memory.
type Counter struct {
	mu     sync.RWMutex
	data   []EgressRecord
	nodeID int32

	// checkpointMu serializes Checkpoint calls — it's reachable from two
	// independent, concurrently-running callers (the background
	// checkpoint ticker and the on-demand POST /billing/checkpoint
	// endpoint, see cmd/purwabaya's cmdServe and httpapi's
	// handleBillingCheckpoint), but the *CheckpointLog and *PushConn
	// Checkpoint drives are each documented as not safe for concurrent
	// use. A separate mutex from mu (not reused) since Checkpoint itself
	// takes mu.RLock() partway through — locking mu for the whole call
	// would deadlock against that.
	checkpointMu sync.Mutex
}

// New creates an empty Counter. nodeID (see --node-id, parsed from its
// string flag value into int32 by cmdServe — sequential and bounded, no
// reason for it to be free-form text) is stamped onto every
// CheckpointEntry Counter.Checkpoint appends (not per-EgressRecord —
// every record in one checkpoint tick came from the same purwabaya
// instance, so it only needs saying once), so downstream consumers (the
// checkpoint file, the push to Caraka Cloud) can tell which instance a
// snapshot came from.
func New(nodeID int32) *Counter {
	return &Counter{nodeID: nodeID}
}

// Replace atomically swaps the entire in-memory ledger with records.
// Used by CollectEgress, which always recomputes the ledger from scratch
// on every call (reading a fresh absolute value straight from the
// kernel, immediately followed by a reset — see Counter.Checkpoint)
// rather than incrementally updating individual records, so there's
// nothing to preserve from the previous snapshot.
func (c *Counter) Replace(records []EgressRecord) {
	c.mu.Lock()
	c.data = records
	c.mu.Unlock()
}

// Records returns a copy of all accumulated egress records, safe to use
// without holding the lock (e.g. for GET /billing aggregation).
func (c *Counter) Records() []EgressRecord {
	c.mu.RLock()
	defer c.mu.RUnlock()

	out := make([]EgressRecord, len(c.data))
	copy(out, c.data)
	return out
}

// startTickerLoop runs fn every interval in the background until the
// returned stop func is called — used by StartCheckpointLoop so it can be
// shut down cleanly (e.g. on server shutdown) instead of running until
// process exit.
func startTickerLoop(interval time.Duration, fn func()) (stop func()) {
	ticker := time.NewTicker(interval)
	done := make(chan struct{})
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				fn()
			}
		}
	}()
	return func() { close(done) }
}
