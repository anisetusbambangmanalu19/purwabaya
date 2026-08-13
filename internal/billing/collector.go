package billing

import (
	"time"

	"equnix.asia/purwabaya/internal/nftx"
)

// CollectEgress polls the live per-assignment egress counters and
// rebuilds c's in-memory ledger — one EgressRecord per user, its
// BytesEgress the sum across every assignment that user currently owns,
// with EgressRecord.Assignments listing which ip+port(s) contributed. A
// user with several simultaneous assignments still gets exactly one
// EgressRecord, not one row per assignment. Always recomputed from
// scratch (Counter.Replace, not an incremental upsert) since Checkpoint
// (checkpoint.go) is CollectEgress's only caller and always resets the
// kernel counters (via nftx.ResetAllCounters, one command for the whole
// table — see there) right after collecting, so there's never prior
// state worth preserving between one call and the next.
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

	// order preserves first-seen order of user IDs (map iteration order
	// is otherwise random in Go), so the resulting ledger is stable
	// across ticks rather than shuffled every checkpoint.
	var order []int32
	byUser := make(map[int32]*EgressRecord)

	for _, a := range state.Assignments {
		cnt, ok := egress[a.ID]
		if !ok {
			continue
		}

		rec, exists := byUser[a.UserID]
		if !exists {
			rec = &EgressRecord{UserID: a.UserID, Timestamp: now.Unix(), NodeID: c.nodeID}
			byUser[a.UserID] = rec
			order = append(order, a.UserID)
		}
		rec.BytesEgress += cnt.Bytes
		rec.Assignments = append(rec.Assignments, AssignmentEgress{
			PublicIP:   a.PublicIP,
			PublicPort: a.PublicPort,
		})
	}

	records := make([]EgressRecord, 0, len(order))
	for _, userID := range order {
		records = append(records, *byUser[userID])
	}
	c.Replace(records)

	return nil
}
