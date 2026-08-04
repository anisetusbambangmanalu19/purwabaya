# equnix.asia/purwabaya/internal/billing

```text
package billing // import "equnix.asia/purwabaya/internal/billing"

Package billing implements purwabaya's per-user egress accounting (dev plan §1):
an in-memory ledger of accumulated egress bytes.

CONSTANTS

const DefaultCheckpointInterval = 60 * time.Second
    DefaultCheckpointInterval is the default checkpoint interval.

const DefaultCheckpointPath = "/mnt/nvme/billing/checkpoint.gob"
    DefaultCheckpointPath is the default billing checkpoint file location (dev
    plan §3.3).


TYPES

type Counter struct {
	// Has unexported fields.
}
    Counter menyimpan seluruh EgressRecord di memory.

func New() *Counter
    New creates an empty Counter.

func (c *Counter) Checkpoint(path string) error
    Checkpoint menulis snapshot seluruh data ke path (dev plan §3.1).
    Sifatnya dump snapshot — memory tidak di-flush setelah checkpoint. Ditulis
    ke file sementara di direktori yang sama dulu, baru di-rename secara atomic
    ke path aslinya — jadi kalau penulisan gagal di tengah jalan (disk penuh,
    dll), checkpoint yang lama (kalau ada) tetap utuh, nggak ke-overwrite jadi
    setengah/korup. Direktorinya dibikin otomatis kalau belum ada (os.MkdirAll)
    — sebelumnya fresh deployment yang belum punya --checkpoint-path's directory
    akan gagal terus tiap tick tanpa pernah kesimpen sama sekali, cuma ke-log
    tanpa ada yang sadar.

func (c *Counter) CollectEgress() error
    CollectEgress polls the live per-assignment egress counters and folds
    them into c. Each poll overwrites BytesEgress with the current absolute
    kernel value (see Counter.Upsert) rather than accumulating a delta,
    and recomputes Duration as elapsed seconds since the assignment was first
    applied (Assignment.CreatedAt).

func (c *Counter) Records() []EgressRecord
    Records returns a copy of all accumulated egress records, safe to use
    without holding the lock (e.g. for GET /billing aggregation).

func (c *Counter) Restore(path string) error
    Restore membaca checkpoint dari path saat startup (dev plan §3.4).
    A corrupt/unreadable file is returned as an error rather than swallowed
    — callers should treat this as non-fatal (log and continue with an empty
    ledger) since the checkpoint is a safety net, not the source of truth (dev
    plan §3: "bukan mekanisme transaksional").

func (c *Counter) StartCheckpointLoop(interval time.Duration, path string) (stop func())
    StartCheckpointLoop menjalankan Checkpoint secara berkala (dev plan §3.2).
    The returned stop func shuts the loop down cleanly (e.g. on server
    shutdown); callers that don't need to stop it early can ignore it.

func (c *Counter) StartEgressCollectLoop(interval time.Duration) (stop func())
    StartEgressCollectLoop polls CollectEgress on interval in the background.
    The returned stop func shuts the loop down cleanly (e.g. on server
    shutdown); callers that don't need to stop it early can ignore it.

func (c *Counter) Upsert(assignmentID, userID int32, senderIP uint32, bytesEgress uint64, duration uint32, at time.Time)
    Upsert sets the accumulated egress for assignmentID, creating the record
    if it doesn't exist yet. bytesEgress is the current absolute total read
    from the kernel counter (named counter objects are cumulative and survive
    Render's flush/rebuild — see nftx.EgressCounterPrefix), so this overwrites
    rather than adds a delta. duration is the total seconds since the assignment
    was first applied (now - Assignment.CreatedAt), also an absolute value
    recomputed on every call rather than accumulated.

type EgressRecord struct {
	Timestamp    int64  // unix time, waktu update terakhir
	UserID       int32  // dikirim oleh caller saat assign
	IPSender     uint32 // IP internal, direduksi/disederhanakan
	BytesEgress  uint64 // akumulasi total bytes egress
	Duration     uint32 // detik, total durasi aktif
	AssignmentID int32  // assignment nftables asal — disambiguasi user_id yang sama di beberapa assignment (mis. satu IP beda port)
}
    EgressRecord merepresentasikan satu entri akumulasi egress.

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
