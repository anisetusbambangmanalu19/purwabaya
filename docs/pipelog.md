# equnix.asia/purwabaya/internal/pipelog

```text
package pipelog // import "equnix.asia/purwabaya/internal/pipelog"

Package pipelog tracks individual TCP connections ("pipes") passing through
purwabaya's managed public IPs, and persists them to disk as two gob files an
external system ("Caraka Cloud") later pulls and ingests: a periodic snapshot
of pipes currently open, and an append-only log of pipes that have finished.
A pipe only ever reaches the transaction log when its FIN is observed — SYN only
starts in-memory tracking (see internal/nftx's synLogRuleText/finLogRuleText and
journal.go's journalctl tailing, which feed Open/Close below).

CONSTANTS

const DefaultSnapshotInterval = 60 * time.Second
    DefaultSnapshotInterval is the default snapshot interval.

const DefaultSnapshotPath = "/mnt/nvme/pipelog/snapshot.gob"
    DefaultSnapshotPath is the default live-pipe snapshot file location.

const DefaultTransactionPath = "/mnt/nvme/pipelog/transactions.gob"
    DefaultTransactionPath is the default finished-pipe transaction log
    location.


FUNCTIONS

func StartJournalTail(tracker *Tracker, txLog *TransactionLog) (stop func(), err error)
    StartJournalTail runs `journalctl -kf -o cat` as a subprocess and
    feeds every PWSYN/PWFIN line the kernel logs (see internal/nftx's
    synLogRuleText/finLogRuleText) into tracker and txLog: a PWSYN line
    opens a pipe (Tracker.Open), a PWFIN line closes it (Tracker.Close) and,
    if it matched an open pipe, appends the resulting Transaction. The nft
    log line already carries the standard netfilter SRC=/DST=/SPT=/DPT= fields
    regardless of the "-o cat" journalctl formatting, since that flag only
    strips journald's own metadata, not the kernel message text.

    The returned stop func kills the subprocess and waits for the scanning
    goroutine to exit before returning, so callers can rely on no more
    Tracker/TransactionLog activity happening once it returns.


TYPES

type LivePipe struct {
	Timestamp int64  // unix time the SYN was observed
	IPSender  uint32 // client source IP, packed like billing.EgressRecord.IPSender
	PublicIP  uint32
	SrcPort   uint16
	DstPort   uint16
}
    LivePipe is one currently-open pipe, as written to the periodic snapshot
    file.

type Tracker struct {
	// Has unexported fields.
}
    Tracker holds every currently-open pipe in memory. It is the only stateful
    piece pipelog has — the transaction log itself is a pure append-only sink
    (see transaction.go), never read back by the tracker.

func New() *Tracker
    New creates an empty Tracker.

func (t *Tracker) Checkpoint(path string) error
    Checkpoint writes every currently-live pipe to path — a dump snapshot,
    same pattern as internal/billing/checkpoint.go's Checkpoint: written to a
    temp file in the same directory first, then renamed into place atomically,
    so a write that fails partway through (disk full, etc.) never corrupts the
    previous, still-good snapshot.

func (t *Tracker) Close(ipSender, publicIP uint32, srcPort, dstPort uint16, at time.Time) (tx Transaction, ok bool)
    Close records an observed FIN: removes the matching pipe from the live set
    and returns the completed Transaction. ok is false if no matching Open was
    ever seen (e.g. pipelog started after the connection did, or the FIN is for
    a 4-tuple purwabaya never logged the SYN for) — callers should simply not
    append anything to the transaction log in that case.

func (t *Tracker) LivePipes() []LivePipe
    LivePipes returns a copy of every currently-open pipe, for the periodic
    snapshot (see snapshot.go).

func (t *Tracker) Open(ipSender, publicIP uint32, srcPort, dstPort uint16, at time.Time)
    Open records a newly-observed SYN as a live pipe. Called once per 4-tuple; a
    second Open for the same 4-tuple (e.g. a retransmitted SYN) just overwrites
    the timestamp rather than erroring — nftables' log rule has no way to
    deduplicate retransmits for us, and treating that as an error would be more
    disruptive than a slightly-refreshed open time.

func (t *Tracker) Restore(path string) error
    Restore reads a snapshot from path at startup and replaces the current
    live set with it wholesale. A missing file is a fresh start, not an error
    (os.IsNotExist -> nil) — same tolerant contract as billing.Counter.Restore,
    since this snapshot is a safety net, not the source of truth: any pipe still
    genuinely open will get its SYN logged again by the kernel's own log rule
    regardless.

func (t *Tracker) StartSnapshotLoop(interval time.Duration, path string) (stop func())
    StartSnapshotLoop runs Checkpoint on interval in the background. The
    returned stop func shuts the loop down cleanly (e.g. on server shutdown);
    callers that don't need to stop it early can ignore it.

type Transaction struct {
	StartTimestamp int64
	EndTimestamp   int64
	IPSender       uint32
	PublicIP       uint32
	SrcPort        uint16
	DstPort        uint16
}
    Transaction is one finished pipe, as appended to the transaction log when
    its FIN is observed.

type TransactionLog struct {
	// Has unexported fields.
}
    TransactionLog is an append-only gob sink for finished pipes. Not safe
    for concurrent Append calls from multiple goroutines — journal.go's single
    tailing loop is the only intended caller.

func OpenTransactionLog(path string) (*TransactionLog, error)
    OpenTransactionLog opens (creating if needed) an append-only file at path
    and wraps it in a single long-lived gob.Encoder. Unlike the snapshot, this
    is meant to be a durable append log rather than a safety net, so a failure
    here is deliberately left for the caller to treat as fatal — there's no
    "just start with an empty ledger" fallback that makes sense for a log whose
    whole point is never losing an entry. The parent directory is created if
    missing (same as nftx.Backup) — O_CREATE only creates the file itself, not
    any missing directory component, and there's no reason a fresh deployment
    that hasn't pre-created --pipe-transaction-path's directory should fail to
    start over that alone.

func (l *TransactionLog) Append(tx Transaction) error
    Append encodes tx and writes it to the log. gob's encoder writes type
    info once per stream and each subsequent Encode call is self-delimiting,
    so a reader just loops Decode until EOF — no manual framing needed on either
    side.

func (l *TransactionLog) Close() error
    Close closes the underlying file.

```
