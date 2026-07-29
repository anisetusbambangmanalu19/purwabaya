package billing

import "sync"

// RuleHandle menyimpan referensi ke satu rule nftables (dev plan §2.3).
type RuleHandle struct {
	UserID int32
	Table  string
	Chain  string
	Handle uint64 // handle rule dari nftables
}

// RuleMapping adalah mapping sequence -> rule handle di memory (dev plan §2.3).
type RuleMapping struct {
	mu    sync.RWMutex
	bySeq map[uint64]RuleHandle
}

// NewRuleMapping creates an empty RuleMapping.
func NewRuleMapping() *RuleMapping {
	return &RuleMapping{bySeq: make(map[uint64]RuleHandle)}
}

// Store records the rule handle for sequence.
func (m *RuleMapping) Store(sequence uint64, h RuleHandle) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bySeq[sequence] = h
}

// Get returns the rule handle stored for sequence, if any.
func (m *RuleMapping) Get(sequence uint64) (RuleHandle, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	h, ok := m.bySeq[sequence]
	return h, ok
}

// Delete removes the mapping for sequence (called after a successful
// deassign).
func (m *RuleMapping) Delete(sequence uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.bySeq, sequence)
}
