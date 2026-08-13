package billing

import (
	"time"

	"equnix.asia/purwabaya/internal/nftx"
)

// CollectEgress polls the live per-assignment egress counters and folds
// them into c. Each poll overwrites BytesEgress with the current absolute
// kernel value (see Counter.Upsert) rather than accumulating a delta.
// Called as the first step of every Counter.Checkpoint tick — it used to
// also run on its own separate --counter-interval ticker
// (StartEgressCollectLoop); that's gone now, collection only ever
// happens on --checkpoint-interval alone.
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
