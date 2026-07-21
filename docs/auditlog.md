# equnix.asia/purwabaya/internal/auditlog

```text
package auditlog // import "equnix.asia/purwabaya/internal/auditlog"

Package auditlog is purwabaya's operational log: which command or HTTP call
happened, when, with which session id, and what it did. Brief §9 asks for
mutations to be recorded "alongside the session id, so you can answer which
session did X" — this is that record. Destination is a user-chosen file
(--log-file / PURWABAYA_LOG_FILE), or stderr by default.

FUNCTIONS

func Open(path string) (*log.Logger, io.Closer, error)
    Open returns a logger writing to path (appending, created if missing),
    or to stderr if path is empty. The returned io.Closer must be closed by the
    caller when logging is no longer needed (a no-op for the stderr case).

```
