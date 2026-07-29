// Package billing implements purwabaya's per-user egress accounting (dev
// plan §1): an in-memory ledger of accumulated egress bytes.
package billing

import (
	"sync"
	"time"
)

// EgressRecord merepresentasikan satu entri akumulasi egress.
type EgressRecord struct {
	Timestamp    int64  // unix time, waktu update terakhir
	UserID       int32  // dikirim oleh caller saat assign
	IPSender     uint32 // IP internal, direduksi/disederhanakan
	BytesEgress  uint64 // akumulasi total bytes egress
	Duration     uint32 // detik, total durasi aktif
	AssignmentID int32  // assignment nftables asal — disambiguasi user_id yang sama di beberapa assignment (mis. satu IP beda port)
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
// nftx.EgressCounterPrefix), so this overwrites rather than adds a delta.
// duration is the total seconds since the assignment was first applied
// (now - Assignment.CreatedAt), also an absolute value recomputed on
// every call rather than accumulated.
func (c *Counter) Upsert(assignmentID, userID int32, senderIP uint32, bytesEgress uint64, duration uint32, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for i := range c.data {
		if c.data[i].AssignmentID == assignmentID {
			c.data[i].Timestamp = at.Unix()
			c.data[i].UserID = userID
			c.data[i].IPSender = senderIP
			c.data[i].BytesEgress = bytesEgress
			c.data[i].Duration = duration
			return
		}
	}
	c.data = append(c.data, EgressRecord{
		Timestamp:    at.Unix(),
		UserID:       userID,
		IPSender:     senderIP,
		BytesEgress:  bytesEgress,
		Duration:     duration,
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
