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
	Timestamp   int64              // unix time, waktu snapshot ini diambil
	Assignments []AssignmentEgress // ip+port assignment mana aja yang nyumbang ke BytesEgress
	NodeID      string             // --node-id proses purwabaya yang ngumpulin record ini — buat bedain instance pas ada banyak purwabaya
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
	nodeID string
}

// New creates an empty Counter. nodeID (see --node-id) is stamped onto
// every EgressRecord CollectEgress builds, so downstream consumers (the
// checkpoint file, the push to Caraka Cloud) can tell which purwabaya
// instance a record came from.
func New(nodeID string) *Counter {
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
