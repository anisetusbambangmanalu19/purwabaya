// Package auditlog is purwabaya's operational log: which command or HTTP
// call happened, when, with which session id, and what it did. Brief §9
// asks for mutations to be recorded "alongside the session id, so you can
// answer which session did X" — this is that record. Destination is a
// user-chosen file (--log-file / PURWABAYA_LOG_FILE), or stderr by default.
package auditlog

import (
	"io"
	"log"
	"os"
)

type nopCloser struct{}

func (nopCloser) Close() error { return nil }

// Open returns a logger writing to path (appending, created if missing),
// or to stderr if path is empty. The returned io.Closer must be closed by
// the caller when logging is no longer needed (a no-op for the stderr
// case).
func Open(path string) (*log.Logger, io.Closer, error) {
	if path == "" {
		return log.New(os.Stderr, "", log.LstdFlags), nopCloser{}, nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return nil, nil, err
	}
	return log.New(f, "", log.LstdFlags), f, nil
}
