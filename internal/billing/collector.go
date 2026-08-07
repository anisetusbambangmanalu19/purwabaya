package billing

import (
	"log"
	"time"

	"equnix.asia/purwabaya/internal/nftx"
)

// CollectEgress polls the live per-assignment egress counters and folds
// them into c. Each poll overwrites BytesEgress with the current absolute
// kernel value (see Counter.Upsert) rather than accumulating a delta.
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
		c.Upsert(a.ID, a.UserID, cnt.Bytes, now)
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
