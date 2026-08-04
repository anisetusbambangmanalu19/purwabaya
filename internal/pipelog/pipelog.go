// Package pipelog tracks individual TCP connections ("pipes") passing
// through purwabaya's managed public IPs, and persists them to disk as
// two gob files an external system ("Caraka Cloud") later pulls and
// ingests: a periodic snapshot of pipes currently open, and an
// append-only log of pipes that have finished. A pipe only ever reaches
// the transaction log when its FIN is observed — SYN only starts
// in-memory tracking (see internal/nftx's synLogRuleText/finLogRuleText
// and journal.go's journalctl tailing, which feed Open/Close below).
package pipelog

import (
	"sync"
	"time"
)

// pipeKey identifies one TCP pipe by its 4-tuple as seen at the managed
// public IP (pre-DNAT, so IPSender is the real client, not the backend).
type pipeKey struct {
	IPSender uint32
	PublicIP uint32
	SrcPort  uint16
	DstPort  uint16
}

// LivePipe is one currently-open pipe, as written to the periodic
// snapshot file.
type LivePipe struct {
	Timestamp int64  // unix time the SYN was observed
	IPSender  uint32 // client source IP, packed like billing.EgressRecord.IPSender
	PublicIP  uint32
	SrcPort   uint16
	DstPort   uint16
}

// Transaction is one finished pipe, as appended to the transaction log
// when its FIN is observed.
type Transaction struct {
	StartTimestamp int64
	EndTimestamp   int64
	IPSender       uint32
	PublicIP       uint32
	SrcPort        uint16
	DstPort        uint16
}

// Tracker holds every currently-open pipe in memory. It is the only
// stateful piece pipelog has — the transaction log itself is a pure
// append-only sink (see transaction.go), never read back by the tracker.
type Tracker struct {
	mu   sync.Mutex
	live map[pipeKey]LivePipe
}

// New creates an empty Tracker.
func New() *Tracker {
	return &Tracker{live: map[pipeKey]LivePipe{}}
}

// Open records a newly-observed SYN as a live pipe. Called once per
// 4-tuple; a second Open for the same 4-tuple (e.g. a retransmitted SYN)
// just overwrites the timestamp rather than erroring — nftables' log rule
// has no way to deduplicate retransmits for us, and treating that as an
// error would be more disruptive than a slightly-refreshed open time.
func (t *Tracker) Open(ipSender, publicIP uint32, srcPort, dstPort uint16, at time.Time) {
	key := pipeKey{IPSender: ipSender, PublicIP: publicIP, SrcPort: srcPort, DstPort: dstPort}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.live[key] = LivePipe{
		Timestamp: at.Unix(),
		IPSender:  ipSender,
		PublicIP:  publicIP,
		SrcPort:   srcPort,
		DstPort:   dstPort,
	}
}

// Close records an observed FIN: removes the matching pipe from the live
// set and returns the completed Transaction. ok is false if no matching
// Open was ever seen (e.g. pipelog started after the connection did, or
// the FIN is for a 4-tuple purwabaya never logged the SYN for) — callers
// should simply not append anything to the transaction log in that case.
func (t *Tracker) Close(ipSender, publicIP uint32, srcPort, dstPort uint16, at time.Time) (tx Transaction, ok bool) {
	key := pipeKey{IPSender: ipSender, PublicIP: publicIP, SrcPort: srcPort, DstPort: dstPort}
	t.mu.Lock()
	defer t.mu.Unlock()
	p, ok := t.live[key]
	if !ok {
		return Transaction{}, false
	}
	delete(t.live, key)
	return Transaction{
		StartTimestamp: p.Timestamp,
		EndTimestamp:   at.Unix(),
		IPSender:       ipSender,
		PublicIP:       publicIP,
		SrcPort:        srcPort,
		DstPort:        dstPort,
	}, true
}

// LivePipes returns a copy of every currently-open pipe, for the periodic
// snapshot (see snapshot.go).
func (t *Tracker) LivePipes() []LivePipe {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]LivePipe, 0, len(t.live))
	for _, p := range t.live {
		out = append(out, p)
	}
	return out
}
