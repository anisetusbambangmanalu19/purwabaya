# equnix.asia/purwabaya/internal/billing

```text
package billing // import "equnix.asia/purwabaya/internal/billing"

Package billing implements purwabaya's per-user egress accounting (dev plan §1):
an in-memory ledger of egress bytes for the current period. "Current period"
since Counter.Checkpoint resets each assignment's kernel counter back to zero
right after snapshotting it — BytesEgress is egress since the last checkpoint,
not a lifetime running total; the full history lives across entries in the
append-only checkpoint log (see checkpoint.go's CheckpointLog), not in this
in-memory ledger.

CONSTANTS

const DefaultCheckpointInterval = time.Minute
    DefaultCheckpointInterval is the default checkpoint interval.
    A checkpoint tick is also when each assignment's egress counter gets flushed
    (unconditionally — see Counter.Checkpoint) — this is the period length
    billing operates on, not just a background-loop cadence.

const DefaultCheckpointPath = "/mnt/nvme/billing/checkpoint.gob"
    DefaultCheckpointPath is the default billing checkpoint file location (dev
    plan §3.3).

const DefaultPushTCPAddr = "dev.caraka.cloud:9280"
    DefaultPushTCPAddr is Caraka Cloud's dev raw TCP ingest listener. Override
    with --checkpoint-tcp-addr for other environments; empty disables this path
    entirely.


TYPES

type AssignmentEgress struct {
	PublicIP   string // public IP assignment ini
	PublicPort int    // 0 untuk host-block/host-passthru (seluruh IP, bukan port tertentu); port publik untuk assignment tipe port
}
    AssignmentEgress identifies one assignment (by its public ip+port) that
    contributed to its owning EgressRecord's BytesEgress total.

type CheckpointEntry struct {
	Timestamp int64
	NodeID    int32
	Records   []EgressRecord
}
    CheckpointEntry is one point-in-time dump of the whole ledger, as appended
    to the checkpoint log every --checkpoint-interval tick. Timestamp is
    when this snapshot was taken; NodeID is which purwabaya instance took it
    (--node-id, int32 — sequential and bounded, not free-form text). Neither
    lives on EgressRecord itself — every record in the same entry shares the
    same snapshot time and the same instance, so stating either per-record would
    just repeat the same value across the whole slice.

func DecodeCheckpointEntries(path string) ([]CheckpointEntry, error)
    DecodeCheckpointEntries reads every CheckpointEntry in the checkpoint file
    at path, oldest first — see CheckpointLog's doc comment for the on-disk
    framing this reads (length-prefixed, independently-decodable frames, not one
    continuous gob stream). A missing file is treated as empty (fresh start),
    not an error. Used by Restore (to find the last entry) — needs the decoded
    entries rather than the raw bytes CheckpointLog.ReadBytes returns for
    pushing.

type CheckpointLog struct {
	// Has unexported fields.
}
    CheckpointLog is a sink for CheckpointEntry snapshots, doubling as a local
    delivery outbox for the TCP push to Caraka Cloud (see Counter.Checkpoint):
    every tick's Append adds a new entry rather than replacing the last one,
    so entries accumulate here until a push actually succeeds, at which point
    Clear empties the file back out. An HTTP push used to also use this same
    ReadBytes/Clear pattern (internal/billing/push.go, PushCheckpoint) —
    that file has since been deleted outright at explicit request, not just
    pulled out of the active checkpoint flow; don't reintroduce an HTTP push
    path without being asked. Not safe for concurrent Append/Clear/ReadBytes
    calls from multiple goroutines — the checkpoint ticker loop (and, via the
    on-demand /billing/checkpoint endpoint, one HTTP request at a time) is the
    only intended caller.

    On-disk format: a sequence of independently-decodable frames, each a 4-byte
    big-endian length prefix followed by that many bytes of a *self-contained*
    gob encoding of one CheckpointEntry (its own gob type info included,
    not shared with any other frame) — see Append and readCheckpointEntry. This
    isn't for TCP framing (PushConn.Push still just writes whatever ReadBytes
    returns as-is, no extra wrapping on top) — it's because OpenCheckpointLog
    is called fresh on every serve restart, appending a brand new gob.Encoder's
    output onto bytes an *earlier* encoder instance already wrote. A single
    long-lived gob.Encoder writing one continuous stream (the previous
    design) breaks under that: gob type IDs are scoped per Encoder instance,
    so a lone gob.Decoder reading straight through re-encounters what looks like
    a duplicate type definition once it crosses from one encoder's output into
    the next and fails with "gob: duplicate type received". Framing each entry
    with its own length prefix and its own from-scratch Encoder/Decoder makes
    every entry decodable on its own, independent of how many separate process
    lifetimes wrote to the file.

func OpenCheckpointLog(path string) (*CheckpointLog, error)
    OpenCheckpointLog opens (creating it, and its parent directory if missing,
    if needed) an append-only file at path.

func (l *CheckpointLog) Append(entry CheckpointEntry) error
    Append gob-encodes entry into its own self-contained buffer (a fresh
    gob.Encoder, carrying its own type info — see CheckpointLog's doc comment
    for why) and writes it to the log as a 4-byte big-endian length prefix
    followed by that many bytes of the encoding.

func (l *CheckpointLog) Clear() error
    Clear truncates the log back to empty and starts a fresh gob stream —
    called once a push has successfully delivered everything that was in the
    file, so the next Append starts a clean outbox instead of re-sending
    already-delivered entries on every future tick.

    Always attempts the reopen even if closing the old handle failed, so l.f
    ends up pointed at a working file whenever the reopen itself succeeds —
    leaving l.f on a stale/closed handle after a failed Close would otherwise
    permanently break every future Append.

func (l *CheckpointLog) Close() error
    Close closes the underlying file.

func (l *CheckpointLog) ReadBytes() ([]byte, error)
    ReadBytes returns the raw gob-encoded bytes currently sitting in the log
    file, exactly as stored on disk — everything still pending delivery to
    Caraka Cloud, unparsed (including whatever Append just wrote, since a
    plain os.File write is immediately visible to a separate read of the same
    underlying file, no extra flush needed). This is what PushConn.Push sends
    as-is (see its doc comment), so the wire payload is identical to the file's
    own on-disk encoding — no encryption/JSON transform/re-encode step in
    between. A missing file reads as an empty (nil) payload, not an error.

type Counter struct {
	// Has unexported fields.
}
    Counter menyimpan seluruh EgressRecord di memory.

func New(nodeID int32) *Counter
    New creates an empty Counter. nodeID (see --node-id, parsed from its
    string flag value into int32 by cmdServe — sequential and bounded,
    no reason for it to be free-form text) is stamped onto every CheckpointEntry
    Counter.Checkpoint appends (not per-EgressRecord — every record in one
    checkpoint tick came from the same purwabaya instance, so it only needs
    saying once), so downstream consumers (the checkpoint file, the push to
    Caraka Cloud) can tell which instance a snapshot came from.

func (c *Counter) Checkpoint(ckLog *CheckpointLog, push *PushConn) error
    Checkpoint polls live nftables egress counters into the ledger
    (CollectEgress — "snapshot", one entry per user with a per-assignment
    ip+port breakdown), flushes every counter in the filter table to zero right
    away (nftx.ResetAllCounters — "flush", unconditional, before the entry is
    even written), appends that snapshot to ckLog ("append"), then, if push is
    non-nil, attempts to deliver everything currently pending in ckLog there
    ("push"):

      - snapshot: CollectEgress reads nftables directly and replaces c's
        in-memory ledger with one EgressRecord per user — BytesEgress summed
        across every assignment that user owns, with EgressRecord.Assignments
        listing which ip+port(s) it came from (Counter.Replace) —
        this used to run on its own separate --counter-interval ticker
        (StartEgressCollectLoop); that's gone, collection now only ever happens
        as the first step of a checkpoint, on --checkpoint-interval alone.
      - flush: nftx.ResetAllCounters resets every counter in the filter table in
        one command, not gated on the push below. This is a one-shot table-wide
        reset, not scoped to just the assignments this tick collected — at
        explicit request, accepting that it also resets the unrelated per-IP
        ingress counter internal/counter reads (see ResetAllCounters's doc
        comment for the full tradeoff). Don't reintroduce a per-assignment reset
        loop without being asked — that approach (nftx.ResetEgressCounter) has
        been removed, not just left dangling.
      - append: the just-collected snapshot goes into ckLog
      - push: push.Push sends *everything* still in ckLog (this tick's entry
        plus any earlier ones that failed to deliver — see ReadBytes), not just
        the entry just appended, over push's persistent TCP connection (reused
        across ticks — see PushConn)
      - on success: ckLog.Clear() empties the file — those entries are now
        Caraka Cloud's problem, no need to keep resending them
      - on failure (including timeout): the file is left alone, retried bundled
        with whatever new entry the next checkpoint tick appends

    There used to also be a separate HTTP push here, with this exact same outbox
    pattern — pulled out of this function on purpose, not because it didn't
    work, then later deleted outright (internal/billing/push.go) at explicit
    request rather than left dangling. Don't reintroduce an HTTP push path
    without being asked.

func (c *Counter) CollectEgress() error
    CollectEgress polls the live per-assignment egress counters and rebuilds c's
    in-memory ledger — one EgressRecord per user, its BytesEgress the sum across
    every assignment that user currently owns, with EgressRecord.Assignments
    listing which ip+port(s) contributed. A user with several simultaneous
    assignments still gets exactly one EgressRecord, not one row per assignment.
    Always recomputed from scratch (Counter.Replace, not an incremental upsert)
    since Checkpoint (checkpoint.go) is CollectEgress's only caller and always
    resets the kernel counters (via nftx.ResetAllCounters, one command for the
    whole table — see there) right after collecting, so there's never prior
    state worth preserving between one call and the next.

func (c *Counter) Records() []EgressRecord
    Records returns a copy of all accumulated egress records, safe to use
    without holding the lock (e.g. for GET /billing aggregation).

func (c *Counter) Replace(records []EgressRecord)
    Replace atomically swaps the entire in-memory ledger with records.
    Used by CollectEgress, which always recomputes the ledger from scratch
    on every call (reading a fresh absolute value straight from the kernel,
    immediately followed by a reset — see Counter.Checkpoint) rather than
    incrementally updating individual records, so there's nothing to preserve
    from the previous snapshot.

func (c *Counter) Restore(path string) error
    Restore membaca checkpoint dari path saat startup (dev plan §3.4). Reads
    every entry currently pending in the file (see decodeCheckpointEntries) and
    keeps the last one — the most recent snapshot wins; each entry is already a
    complete point-in-time dump, not a delta, so there's nothing to merge across
    entries. Older entries left in the file (e.g. from a push that failed before
    a restart) are deliberately not touched here — they're still owed to Caraka
    Cloud and stay in the file for the next checkpoint's push attempt to pick
    up. A corrupt/unreadable file is returned as an error rather than swallowed
    — callers should treat this as non-fatal (log and continue with an empty
    ledger) since the checkpoint is a safety net, not the source of truth (dev
    plan §3: "bukan mekanisme transaksional").

func (c *Counter) StartCheckpointLoop(interval time.Duration, ckLog *CheckpointLog, push *PushConn) (stop func())
    StartCheckpointLoop menjalankan Checkpoint secara berkala (dev plan §3.2).
    The returned stop func shuts the loop down cleanly (e.g. on server
    shutdown); callers that don't need to stop it early can ignore it. push may
    be nil (TCP push disabled, see cmdServe's --checkpoint-tcp-addr) — this does
    not close push, that's the caller's responsibility (see PushConn.Close),
    since the same *PushConn is also handed to handleBillingCheckpoint for
    on-demand triggers sharing this one persistent connection.

type EgressRecord struct {
	UserID      int32              // dikirim oleh caller saat assign
	BytesEgress uint64             // total egress semua assignment milik user ini, sejak checkpoint terakhir (bukan lifetime total)
	Assignments []AssignmentEgress // ip+port assignment mana aja yang nyumbang ke BytesEgress
}
    EgressRecord merepresentasikan total akumulasi egress satu user untuk
    periode berjalan (sejak checkpoint terakhir — lihat Counter.Checkpoint).
    BytesEgress is the total across every assignment that user currently owns
    (one user can have several simultaneous assignments, e.g. one IP plus a few
    port mappings, each with its own independent kernel counter) — Assignments
    just lists which public ip[:port](s) that total came from, an identity
    breakdown only (no per-assignment byte amount or internal ID kept here).

type PushConn struct {
	// Has unexported fields.
}
    PushConn is a persistent TCP connection to Caraka Cloud's checkpoint
    ingest listener, reused across checkpoint ticks instead of dialing a
    fresh connection every push — Push lazily dials on first use (or after a
    previous failure closed the connection) and keeps it open across calls.
    Not safe for concurrent use — same single-caller assumption as CheckpointLog
    (the checkpoint ticker loop, or one HTTP request at a time via the on-demand
    /billing/checkpoint endpoint).

func NewPushConn(addr string) *PushConn
    NewPushConn returns a PushConn targeting addr. No connection is opened yet —
    that happens lazily on the first Push call.

func (p *PushConn) Close() error
    Close closes the underlying connection, if one is currently open. Safe to
    call even if no connection was ever established.

func (p *PushConn) Push(payload []byte) (respLine string, err error)
    Push writes payload — the checkpoint log's own raw bytes, see
    CheckpointLog.ReadBytes — over p's persistent TCP connection as-is, no extra
    wrapping/encryption/JSON/other transform added on top. Billing checkpoint
    pushes are plain, unencrypted raw gob bytes; an encryption scheme was tried
    here and deliberately removed — don't reintroduce one without being asked.

    payload is not itself a bare gob stream, though: it's already framed at
    the CheckpointLog level as one or more repetitions of [4-byte big-endian
    length][that many bytes of one self-contained gob-encoded CheckpointEntry]
    — see CheckpointLog's doc comment for why. The receiver needs to understand
    that per-entry framing, not just point a gob.Decoder at the raw connection.
    After writing, reads a single newline-terminated line back as whatever
    ack/response the listener sends (the response itself is assumed to be short
    text, not gob).

    If no connection is currently open (first call, or the previous call left
    one broken), Push dials a fresh one first. Any write/read failure closes and
    discards the connection so the next Push call redials from scratch instead
    of reusing something known-broken — a dead connection isn't retried in
    place, the retry happens at the next checkpoint tick via a brand new dial.

    respLine is returned alongside a non-nil err too, whenever a read was
    attempted — e.g. if the listener closed the connection right after writing
    some bytes but before a trailing newline, those bytes still come back in
    respLine even though err reports the read as failed (bufio.ReadString
    returns its partial buffer on any error). Useful for seeing exactly what a
    misbehaving/rejecting listener actually sent instead of only "read response:
    EOF" with nothing to go on. Before a read is even attempted (dial/write
    failure), respLine is "".

type RuleHandle struct {
	UserID int32
	Table  string
	Chain  string
	Handle uint64 // handle rule dari nftables
}
    RuleHandle menyimpan referensi ke satu rule nftables (dev plan §2.3).

type RuleMapping struct {
	// Has unexported fields.
}
    RuleMapping adalah mapping sequence -> rule handle di memory (dev plan
    §2.3).

func NewRuleMapping() *RuleMapping
    NewRuleMapping creates an empty RuleMapping.

func (m *RuleMapping) Delete(sequence uint64)
    Delete removes the mapping for sequence (called after a successful
    deassign).

func (m *RuleMapping) Get(sequence uint64) (RuleHandle, bool)
    Get returns the rule handle stored for sequence, if any.

func (m *RuleMapping) Store(sequence uint64, h RuleHandle)
    Store records the rule handle for sequence.

```
