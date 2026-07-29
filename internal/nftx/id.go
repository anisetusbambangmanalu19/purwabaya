package nftx

// NextID returns the next auto-increment ID for a State: one past the
// highest ID currently present across Assignments and ACL entries (shared
// sequence, per brief BR-01 — "uniform for all kinds of entry"). Since
// there's no database, the current ruleset itself is the only place an ID
// sequence can live, so a fresh ID is always derived by scanning it rather
// than from a clock or in-process counter (which can't survive/coordinate
// across the separate processes a CLI invocation spawns). Plain sequential
// (not date-based) so this same value can double as the billing sequence
// used to key RuleMapping.bySeq (dev plan §2.3) for mapping to a rule
// handle.
func NextID(st State) int32 {
	var max int32
	for _, a := range st.Assignments {
		if a.ID > max {
			max = a.ID
		}
	}
	for _, e := range st.ACL {
		if e.ID > max {
			max = e.ID
		}
	}
	return max + 1
}
