# equnix.asia/purwabaya/internal/replication

```text
package replication // import "equnix.asia/purwabaya/internal/replication"

Package replication forwards every mutating purwabaya API call to configured
"mainwall" peer node(s), so both stay in sync (brief §10). The HTTP layer
decides *what* to forward (method/path/body/session); this package only decides
*how*: synchronously (strict) or fire-and-forget with bounded retry (eventual,
the recommended default).

CONSTANTS

const SessionHeader = sessionHeader

FUNCTIONS

func AssignedIDFromHeader(h http.Header) (int32, bool)
    AssignedIDFromHeader extracts the primary-generated ID from a replicated
    create request, if present (0, false otherwise). Only meaningful when
    IsReplicated(h) is true — a normal caller never sets this header.

func IsReplicated(h http.Header) bool
    IsReplicated reports whether an incoming request already went through a
    replication forward (FR-21: a replica must not re-forward it again).


TYPES

type Config struct {
	Peers      []string
	Mode       Mode
	NodeID     string // sent as X-Replicated-From, so the peer won't re-forward
	MaxRetries int
	HTTPClient *http.Client
}

type Mode string

const (
	ModeEventual Mode = "eventual"
	ModeStrict   Mode = "strict"
)
type Operation struct {
	Method    string `json:"method"`
	Path      string `json:"path"`
	Body      []byte `json:"body"`
	SessionID string `json:"session_id"`
	// AssignedID is set for create operations (assign/whitelist/blacklist):
	// the ID the primary already generated, sent as a header rather than a
	// body field so the public request schema never has to mention "id" —
	// callers never supply one, purwabaya always generates it (FR-20 only
	// needs the replica to apply the *same* ID, which is an internal
	// primary<->replica concern, not a caller-facing one).
	AssignedID int32 `json:"assigned_id,omitempty"`
}
    Operation is one mutating call to replay on a peer, verbatim.

type PendingEntry struct {
	Peer      string    `json:"peer"`
	Op        Operation `json:"op"`
	Attempts  int       `json:"attempts"`
	LastError string    `json:"last_error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

type Replicator interface {
	Push(op Operation) error
	ListPending() []PendingEntry
	Resync(peer string) error
	SendOnce(peer string, op Operation) (statusCode int, err error)
}
    Replicator forwards an Operation to every configured peer. Push never blocks
    the caller in eventual mode; it returns an error in strict mode if any peer
    failed, which the HTTP layer maps to 502.

func New(cfg Config) Replicator

```
