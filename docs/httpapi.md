# equnix.asia/purwabaya/internal/httpapi

```text
package httpapi // import "equnix.asia/purwabaya/internal/httpapi"

Package httpapi exposes the Manager's 10 functions as an HTTP JSON API (brief
§8), guarded by a lightweight session-id-presence check (§9), and forwards every
mutating call to configured replica(s) (§10).

TYPES

type Server struct {
	// Has unexported fields.
}

func New(mgr *manager.Manager, repl replication.Replicator, logger *log.Logger, billingCounter *billing.Counter, checkpointPath string) *Server
    New builds a Server. logger may be nil, in which case requests are logged to
    stderr (see auditlog.Open, which callers typically use to build this logger
    from --log-file). billingCounter is the ledger populated by the egress
    collect loop (dev plan Fase 1) — GET /billing reads from it. checkpointPath
    is the same file the billing checkpoint loop writes to and cmdServe restores
    from at startup — POST /billing/restore re-reads it on demand, always from
    this configured path rather than one supplied by the caller (the HTTP API
    never takes an arbitrary filesystem path from a request body).

func (s *Server) Handler() http.Handler

```
