# equnix.asia/purwabaya/internal/httpapi

```text
package httpapi // import "equnix.asia/purwabaya/internal/httpapi"

Package httpapi exposes the Manager's 10 functions as an HTTP JSON
API (brief §8), guarded by real encrypted-session authentication via
internal/sessionauth by default — downgraded to a no-op passthrough
(X-Session-Id not required or checked at all, per §9's original presence-only
posture) only when $PURWABAYA_SESSION_AUTH is set to 0/false/off/no (see
cmdServe/sessionMiddleware) — and forwards every mutating call to configured
replica(s) (§10).

TYPES

type Server struct {
	// Has unexported fields.
}

func New(mgr *manager.Manager, repl replication.Replicator, logger *log.Logger, billingCounter *billing.Counter, checkpointPath string, checkpointLog *billing.CheckpointLog, checkpointTCP *billing.PushConn, sessionKey *sessionauth.KeyPair, sessionStore *sessionauth.Store, sessionAuthEnabled bool, nodeID int32) *Server
    New builds a Server. logger may be nil, in which case requests are logged to
    stderr (see auditlog.Open, which callers typically use to build this logger
    from --log-file). billingCounter is the ledger populated by the egress
    collect loop (dev plan Fase 1) — GET /billing reads from it. checkpointPath
    is the same file the billing checkpoint loop writes to and cmdServe
    restores from at startup — POST /billing/restore re-reads it on demand,
    always from this configured path rather than one supplied by the caller (the
    HTTP API never takes an arbitrary filesystem path from a request body).
    checkpointLog and checkpointTCP mirror cmdServe's own StartCheckpointLoop
    wiring — POST /billing/checkpoint triggers a checkpoint on demand through
    the exact same *billing.CheckpointLog and *billing.PushConn the background
    ticker uses (the persistent TCP connection to Caraka Cloud is shared,
    not redialed per trigger), so a manual trigger and a scheduled tick
    behave identically. checkpointLog is nil when cmdServe couldn't open the
    checkpoint file (checkpointing disabled for this run); checkpointTCP is
    nil when --checkpoint-tcp-addr is empty (push disabled); either nil case
    is handled by the callee (billing.Counter.Checkpoint), not specially here.
    sessionKey is always non-nil (cmdServe loads/generates it unconditionally).
    sessionAuthEnabled ($PURWABAYA_SESSION_AUTH — see cmdServe, on by default)
    is the separate toggle for whether sessionMiddleware/ handleNewSession
    actually enforce/use sessionKey against incoming requests; with it false,
    X-Session-Id isn't required or checked at all, even though the key itself
    exists. nodeID (see --node-id) is echoed back in plain, in the POST /session
    response (see handleNewSession) — same value billing.CheckpointEntry.NodeID
    carries on every checkpoint push, so the caller can correlate this node's
    identity without waiting for its first checkpoint.

func (s *Server) Handler() http.Handler

```
