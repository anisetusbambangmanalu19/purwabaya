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

const DefaultCheckpointInterval = time.Hour
    DefaultCheckpointInterval is the default checkpoint interval. Hourly by
    default since a checkpoint tick is now also when each assignment's egress
    counter gets flushed (see Counter.Checkpoint) — this is the period length
    billing operates on, not just a background-loop cadence.

const DefaultCheckpointPath = "/mnt/nvme/billing/checkpoint.gob"
    DefaultCheckpointPath is the default billing checkpoint file location (dev
    plan §3.3).

const DefaultPushURL = ""
    DefaultPushURL is a placeholder — the real external billing app's address
    isn't known yet. Empty disables pushing entirely; nothing happens unless
    --checkpoint-push-url is explicitly set.


FUNCTIONS

func PushCheckpoint(url string, entry CheckpointEntry) error
    PushCheckpoint POSTs entry's rows as a JSON array to url. Callers should
    skip calling this entirely when url is empty (see Counter.Checkpoint)
    — there's no default target, pushing is opt-in once a real address is
    configured via --checkpoint-push-url.


TYPES

type CheckpointEntry struct {
	Timestamp int64
	Records   []EgressRecord
}
    CheckpointEntry is one point-in-time dump of the whole ledger, as appended
    to the checkpoint log every --checkpoint-interval tick. Timestamp is when
    this snapshot was taken — distinct from each EgressRecord's own Timestamp,
    which is "last updated", not "when this checkpoint was written".

type CheckpointLog struct {
	// Has unexported fields.
}
    CheckpointLog is an append-only gob sink for CheckpointEntry snapshots —
    every tick adds a new entry rather than replacing the last one, so the file
    accumulates a history of what the ledger looked like at each checkpoint. Not
    safe for concurrent Append calls from multiple goroutines — the checkpoint
    ticker loop is the only intended caller.

func OpenCheckpointLog(path string) (*CheckpointLog, error)
    OpenCheckpointLog opens (creating it, and its parent directory if missing,
    if needed) an append-only file at path and wraps it in a single long-lived
    gob.Encoder. gob's encoder writes type info once per stream and each
    subsequent Encode call is self-delimiting, so a reader just loops Decode
    until EOF — no manual framing needed on either side.

func (l *CheckpointLog) Append(entry CheckpointEntry) error
    Append encodes entry and writes it to the log.

func (l *CheckpointLog) Close() error
    Close closes the underlying file.

type CheckpointRow struct {
	SnapshotTimestamp int64  `json:"snapshot_timestamp"`
	UserID            int32  `json:"user_id"`
	BytesEgress       uint64 `json:"bytes_egress"`
	AssignmentID      int32  `json:"assignment_id"`
}
    CheckpointRow is one flat, denormalized row sent to the external
    billing app per assignment in a checkpoint snapshot — same data as
    CheckpointEntry/EgressRecord, just flattened (SnapshotTimestamp repeated on
    every row from the same tick, instead of one shared wrapper timestamp with
    a nested record list) so the receiver can insert each row straight into a
    DB table without unpacking anything first. This is a JSON-only shape — it
    has no bearing on the gob file (CheckpointEntry/CheckpointLog), which keeps
    saving exactly as before.

type Counter struct {
	// Has unexported fields.
}
    Counter menyimpan seluruh EgressRecord di memory.

func New() *Counter
    New creates an empty Counter.

func (c *Counter) Checkpoint(ckLog *CheckpointLog) error
    Checkpoint appends a snapshot of the whole ledger to ckLog (dev plan §3.1,
    since extended to append-only — see CheckpointLog), then flushes every
    assignment it just snapshotted: each one's named egress counter is reset to
    zero in the kernel (nftx.ResetEgressCounter). This turns BytesEgress from
    a lifetime running total into "egress since the last checkpoint" — each
    CheckpointEntry now represents one period's worth of traffic, not a growing
    cumulative figure, so a full history lives in the append-only log rather
    than a single ever-growing number.

    The snapshot write is the half that matters most: if a reset fails for
    some assignment, that's logged and the rest still get reset — it never
    makes Checkpoint itself return an error, since the data was already safely
    appended before any reset was attempted.

func (c *Counter) CollectEgress() error
    CollectEgress polls the live per-assignment egress counters and folds them
    into c. Each poll overwrites BytesEgress with the current absolute kernel
    value (see Counter.Upsert) rather than accumulating a delta.

func (c *Counter) Records() []EgressRecord
    Records returns a copy of all accumulated egress records, safe to use
    without holding the lock (e.g. for GET /billing aggregation).

func (c *Counter) Restore(path string) error
    Restore membaca checkpoint dari path saat startup (dev plan §3.4).
    Since the file is now an append-only history of CheckpointEntry snapshots
    (see CheckpointLog), this reads every entry and keeps the last one — the
    most recent snapshot wins; each entry is already a complete point-in-time
    dump, not a delta, so there's nothing to merge across entries.
    A corrupt/unreadable file is returned as an error rather than swallowed
    — callers should treat this as non-fatal (log and continue with an empty
    ledger) since the checkpoint is a safety net, not the source of truth (dev
    plan §3: "bukan mekanisme transaksional").

func (c *Counter) StartCheckpointLoop(interval time.Duration, ckLog *CheckpointLog) (stop func())
    StartCheckpointLoop menjalankan Checkpoint secara berkala (dev plan §3.2).
    The returned stop func shuts the loop down cleanly (e.g. on server
    shutdown); callers that don't need to stop it early can ignore it.

func (c *Counter) StartEgressCollectLoop(interval time.Duration) (stop func())
    StartEgressCollectLoop polls CollectEgress on interval in the background.
    The returned stop func shuts the loop down cleanly (e.g. on server
    shutdown); callers that don't need to stop it early can ignore it.

func (c *Counter) Upsert(assignmentID, userID int32, bytesEgress uint64, at time.Time)
    Upsert sets the accumulated egress for assignmentID, creating the record
    if it doesn't exist yet. bytesEgress is the current absolute total read
    from the kernel counter (named counter objects are cumulative and survive
    Render's flush/rebuild — see nftx.EgressCounterPrefix), so this overwrites
    rather than adds a delta. That absolute value only ever reflects "since
    assignment creation" until the first Counter.Checkpoint runs and resets the
    kernel counter to zero — from then on it's "since the last checkpoint".
    Matching is keyed on assignmentID, not userID — one user can have multiple
    simultaneous assignments (e.g. one IP, several ports), each with its own
    independent kernel counter, so collapsing them to a single per-user record
    here would silently drop every assignment but the last one CollectEgress
    happens to poll on a given tick.

type EgressRecord struct {
	UserID       int32  // dikirim oleh caller saat assign
	BytesEgress  uint64 // bytes egress sejak checkpoint terakhir (bukan lifetime total)
	Timestamp    int64  // unix time, waktu update terakhir
	AssignmentID int32  // assignment nftables asal — disambiguasi user_id yang sama di beberapa assignment (mis. satu IP beda port); tetap dipertahankan sebagai key Upsert meski gak diekspos, biar billing multi-assignment-per-user gak salah hitung
}
    EgressRecord merepresentasikan satu entri akumulasi egress untuk periode
    berjalan (sejak checkpoint terakhir — lihat Counter.Checkpoint).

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
