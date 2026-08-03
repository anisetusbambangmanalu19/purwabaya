# equnix.asia/purwabaya/internal/nftx

```text
package nftx // import "equnix.asia/purwabaya/internal/nftx"

Package nftx renders purwabaya's desired state (assignments, ACL entries,
per-IP settings) into an nft(8) script, and applies it to the live ruleset via
`nft -f -`. There is no separate database: the live kernel ruleset itself is
the only source of truth. App-level metadata that can't be reconstructed from
a rule's own match/verdict expressions (ID, created_at, assignment type/proto,
ACL action/auto-created) is packed into that rule's nft `comment` field (capped
at 128 bytes by the kernel), and read back by LoadState via `nft -j list table`.
Every mutation re-renders the *entire* purwabaya_nat/purwabaya_filter tables
from scratch and reloads them atomically, so there is never partial or
inconsistent state to reason about.

CONSTANTS

const (
	NatTable    = "purwabaya_nat"
	FilterTable = "purwabaya_filter"
	ManagedSet  = "managed_ips"

	// EgressCounterPrefix names the per-assignment named counter object
	// used for egress billing (dev plan Fase 1's "logic capture packet").
	// Named counter objects survive Render's flush/rebuild of the table
	// (verified empirically — flush table clears chain rules, not
	// standalone objects like counters/sets), unlike an anonymous counter
	// embedded directly in a rule.
	EgressCounterPrefix = "egress_"
)
const DefaultBackupDir = "/var/backups/purwabaya"
    DefaultBackupDir is where Backup writes snapshots when the caller hasn't
    configured a different directory.


FUNCTIONS

func Apply(script string) error
    Apply feeds an nft(8) script to `nft -f -` (read from stdin), which loads it
    as a single atomic transaction: either the whole script applies, or none of
    it does. Requires CAP_NET_ADMIN (root).

func Backup(dir string) (path string, err error)
    Backup snapshots the current live state of both purwabaya tables — the
    verbatim `nft list table` output, not our own re-render — to a timestamped
    file under dir, and returns its path. This is meant to run immediately
    before every real Apply, so a bad change can be rolled back with `nft -f
    <backup>`. If neither table exists yet (fresh install, nothing applied
    so far), it still writes an (empty) marker file rather than erroring,
    so callers can rely on Backup always succeeding when dir is writable.

func CheckSyntax(path string) error
    CheckSyntax validates an nft(8) script with `nft -c -f` (check mode):
    parses and resolves it against the live ruleset but never applies anything.
    Used by WriteDryRun so a bad dry-run preview is flagged immediately rather
    than only discovered on a later real Apply.

func DeleteTables() error
    DeleteTables removes both purwabaya tables entirely (used for a clean
    teardown / test reset). Ignores "no such file" errors so it's safe to call
    when the tables don't exist yet.

func FindAssignmentHandle(id int32) (handle uint64, ok bool, err error)
    FindAssignmentHandle re-reads the live prerouting chain and returns the
    current nft rule handle for the DNAT rule belonging to assignment id.
    The handle is only meaningful until the next Apply anywhere in the system
    (a full re-render/reload reassigns handles for every rule), so callers
    should treat it as informational rather than something to rely on for later
    lookups.

func ListRuleset() (string, error)
    ListRuleset returns `nft list ruleset` output, for debugging/verification.

func LoadCounters() (map[string]IPCounter, error)
    LoadCounters reads per-IP counter values from the live filter table. It
    looks for rules with comments in the format "cnt;ip=<publicIP>" and extracts
    the counter expression values. Returns a map keyed by public IP.

func LoadEgressCounters() (map[int32]IPCounter, error)
    LoadEgressCounters reads the named per-assignment egress counter objects
    (see EgressCounterPrefix in render.go) from the live filter table and
    returns their current packet/byte totals keyed by assignment ID. Unlike
    LoadCounters (an anonymous counter embedded in a rule, reset whenever Render
    flushes the chain), these are named counter objects that survive a full
    re-render — see egressCounterRule.

func NextID(st State) int32
    NextID returns the next auto-increment ID for a State: one past the highest
    ID currently present across Assignments and ACL entries (shared sequence,
    per brief BR-01 — "uniform for all kinds of entry"). Since there's no
    database, the current ruleset itself is the only place an ID sequence
    can live, so a fresh ID is always derived by scanning it rather than
    from a clock or in-process counter (which can't survive/coordinate across
    the separate processes a CLI invocation spawns). Plain sequential (not
    date-based) so this same value can double as the billing sequence used to
    key RuleMapping.bySeq (dev plan §2.3) for mapping to a rule handle.

func Render(st State) (string, error)
    Render builds the full nft(8) script for both tables. It re-validates every
    field that ends up embedded in the script text (IPs, ports, proto) even
    though callers should already have validated them — this is the last line of
    defense against script injection before the text is fed to `nft -f` as root.

func WriteDryRun(script string) (path string, err error)
    WriteDryRun writes a rendered script to a temporary .conf file for manual
    review instead of applying it, and validates it with `nft -c -f` (check mode
    — never touches the live ruleset) so a syntax problem surfaces immediately
    rather than silently at the next real Apply. The file opens with a unified
    diff (as `#` comments) against the *current* live ruleset, so the operator
    sees exactly what would change before deciding to re-run the same command
    without --dry-run. The file is always written and its path always returned,
    even when the syntax check or diff computation fails, so the operator has
    something to open.


TYPES

type IPCounter struct {
	Packets uint64
	Bytes   uint64
}
    IPCounter holds packet/byte counts for one public IP.

type State struct {
	Assignments []model.Assignment
	ACL         []model.ACLEntry
	Settings    []model.IPSettings
}
    State is everything the renderer needs to produce the full desired ruleset.
    Callers pass the complete, current contents of the store.

func LoadState() (State, error)
    LoadState reconstructs the full desired-state model by reading back the live
    kernel ruleset: it is the only "database" purwabaya has.

```
