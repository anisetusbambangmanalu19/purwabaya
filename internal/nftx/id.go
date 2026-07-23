package nftx

import "time"

// NextID returns the next ID for a State: today's date as ddmmyy followed
// by a 3-digit zero-padded per-day sequence number, e.g. 230726001 for the
// first entry created on 23 Jul 2026, 230726002 for the second, and so on
// (shared sequence across Assignments and ACL entries, per brief BR-01 —
// "uniform for all kinds of entry"). Since there's no database, the current
// ruleset itself is the only place an ID sequence can live, so a fresh ID
// is always derived by scanning it rather than from an in-process counter
// (which can't survive/coordinate across the separate processes a CLI
// invocation spawns). The 3-digit sequence caps at 999 entries/day; ddmmyy
// keeps the whole value well inside int32 range (max ~311299999).
func NextID(st State) int32 {
	return nextID(st, time.Now())
}

func nextID(st State, now time.Time) int32 {
	base := (int32(now.Day())*10000 + int32(now.Month())*100 + int32(now.Year())%100) * 1000

	var maxSeq int32
	for _, a := range st.Assignments {
		if seq := a.ID - base; a.ID >= base && a.ID < base+1000 && seq > maxSeq {
			maxSeq = seq
		}
	}
	for _, e := range st.ACL {
		if seq := e.ID - base; e.ID >= base && e.ID < base+1000 && seq > maxSeq {
			maxSeq = seq
		}
	}
	return base + maxSeq + 1
}
