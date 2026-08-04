package pipelog

import (
	"encoding/gob"
	"fmt"
	"os"
	"path/filepath"
)

// DefaultTransactionPath is the default finished-pipe transaction log
// location.
const DefaultTransactionPath = "/mnt/nvme/pipelog/transactions.gob"

// TransactionLog is an append-only gob sink for finished pipes. Not safe
// for concurrent Append calls from multiple goroutines — journal.go's
// single tailing loop is the only intended caller.
type TransactionLog struct {
	f   *os.File
	enc *gob.Encoder
}

// OpenTransactionLog opens (creating if needed) an append-only file at
// path and wraps it in a single long-lived gob.Encoder. Unlike the
// snapshot, this is meant to be a durable append log rather than a
// safety net, so a failure here is deliberately left for the caller to
// treat as fatal — there's no "just start with an empty ledger" fallback
// that makes sense for a log whose whole point is never losing an entry.
// The parent directory is created if missing (same as nftx.Backup) —
// O_CREATE only creates the file itself, not any missing directory
// component, and there's no reason a fresh deployment that hasn't
// pre-created --pipe-transaction-path's directory should fail to start
// over that alone.
func OpenTransactionLog(path string) (*TransactionLog, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("pipelog: create directory for %s: %w", path, err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return nil, fmt.Errorf("pipelog: open transaction log %s: %w", path, err)
	}
	return &TransactionLog{f: f, enc: gob.NewEncoder(f)}, nil
}

// Append encodes tx and writes it to the log. gob's encoder writes type
// info once per stream and each subsequent Encode call is
// self-delimiting, so a reader just loops Decode until EOF — no manual
// framing needed on either side.
func (l *TransactionLog) Append(tx Transaction) error {
	if err := l.enc.Encode(tx); err != nil {
		return fmt.Errorf("pipelog: append transaction: %w", err)
	}
	return nil
}

// Close closes the underlying file.
func (l *TransactionLog) Close() error {
	return l.f.Close()
}
