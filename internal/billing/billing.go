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

// EgressRecord merepresentasikan satu entri akumulasi egress untuk
// periode berjalan (sejak checkpoint terakhir — lihat Counter.Checkpoint).
type EgressRecord struct {
	UserID       int32  // dikirim oleh caller saat assign
	BytesEgress  uint64 // bytes egress sejak checkpoint terakhir (bukan lifetime total)
	Timestamp    int64  // unix time, waktu update terakhir
	AssignmentID int32  // assignment nftables asal — disambiguasi user_id yang sama di beberapa assignment (mis. satu IP beda port); tetap dipertahankan sebagai key Upsert meski gak diekspos, biar billing multi-assignment-per-user gak salah hitung
}

// Counter menyimpan seluruh EgressRecord di memory.
type Counter struct {
	mu   sync.RWMutex
	data []EgressRecord
}

// New creates an empty Counter.
func New() *Counter {
	return &Counter{}
}

// Upsert sets the accumulated egress for assignmentID, creating the
// record if it doesn't exist yet. bytesEgress is the current absolute
// total read from the kernel counter (named counter objects are
// cumulative and survive Render's flush/rebuild — see
// nftx.EgressCounterPrefix), so this overwrites rather than adds a
// delta. That absolute value only ever reflects "since assignment
// creation" until the first Counter.Checkpoint runs and resets the
// kernel counter to zero — from then on it's "since the last checkpoint".
// Matching is keyed on assignmentID, not userID — one user can have
// multiple simultaneous assignments (e.g. one IP, several ports), each
// with its own independent kernel counter, so collapsing them to a
// single per-user record here would silently drop every assignment but
// the last one CollectEgress happens to poll on a given tick.
func (c *Counter) Upsert(assignmentID, userID int32, bytesEgress uint64, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for i := range c.data {
		if c.data[i].AssignmentID == assignmentID {
			c.data[i].UserID = userID
			c.data[i].BytesEgress = bytesEgress
			c.data[i].Timestamp = at.Unix()
			return
		}
	}
	c.data = append(c.data, EgressRecord{
		UserID:       userID,
		BytesEgress:  bytesEgress,
		Timestamp:    at.Unix(),
		AssignmentID: assignmentID,
	})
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
// returned stop func is called, shared by StartCheckpointLoop and
// StartEgressCollectLoop so both loops can be shut down cleanly (e.g. on
// server shutdown) instead of running until process exit.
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
