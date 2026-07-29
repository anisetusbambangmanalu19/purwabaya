package billing

import (
	"encoding/binary"
	"log"
	"net"
	"time"

	"equnix.asia/purwabaya/internal/nftx"
)

// CollectEgress polls the live per-assignment egress counters and folds
// them into c. Each poll overwrites BytesEgress with the current absolute
// kernel value (see Counter.Upsert) rather than accumulating a delta, and
// recomputes Duration as elapsed seconds since the assignment was first
// applied (Assignment.CreatedAt).
func (c *Counter) CollectEgress() error {
	state, err := nftx.LoadState()
	if err != nil {
		return err
	}
	egress, err := nftx.LoadEgressCounters()
	if err != nil {
		return err
	}

	now := time.Now()
	for _, a := range state.Assignments {
		cnt, ok := egress[a.ID]
		if !ok {
			continue
		}
		duration := uint32(now.Sub(a.CreatedAt).Seconds())
		c.Upsert(a.ID, a.UserID, ipToUint32(a.LocalIP), cnt.Bytes, duration, now)
	}
	return nil
}

// StartEgressCollectLoop polls CollectEgress on interval in the
// background. The returned stop func shuts the loop down cleanly (e.g. on
// server shutdown); callers that don't need to stop it early can ignore it.
func (c *Counter) StartEgressCollectLoop(interval time.Duration) (stop func()) {
	return startTickerLoop(interval, func() {
		if err := c.CollectEgress(); err != nil {
			log.Printf("egress collect error: %v", err)
		}
	})
}

// ipToUint32 packs an IPv4 dotted-quad string into a uint32, matching
// EgressRecord.IPSender. Returns 0 for anything that isn't a valid IPv4
// address.
func ipToUint32(ip string) uint32 {
	v4 := net.ParseIP(ip).To4()
	if v4 == nil {
		return 0
	}
	return binary.BigEndian.Uint32(v4)
}
