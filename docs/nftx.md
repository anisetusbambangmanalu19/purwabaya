# equnix.asia/purwabaya/internal/nftx

```text
package nftx // import "equnix.asia/purwabaya/internal/nftx"

Package nftx builds small nft(8) scripts for purwabaya's desired state
(assignments, ACL entries, per-IP settings) and applies them to the live ruleset
via `nft -f -`. There is no separate database: the live kernel ruleset itself is
the only source of truth. App-level metadata that can't be reconstructed from
a rule's own match/verdict expressions (ID, created_at, assignment type/proto,
ACL action/auto-created) is packed into that rule's nft `comment` field (capped
at 128 bytes by the kernel), and read back by LoadState via `nft -j list table`.
Every mutation is a small, targeted add/insert/delete script for exactly the one
thing changing (see incremental.go), applied atomically — there is never partial
or inconsistent state to reason about, even though the live tables are no longer
flushed and rebuilt from scratch on each mutation.

CONSTANTS

const (
	NatTable    = "purwabaya_nat"
	FilterTable = "purwabaya_filter"
	ManagedSet  = "managed_ips"

	// EgressCounterPrefix names the per-assignment named counter object
	// used for egress billing (dev plan Fase 1's "logic capture packet").
	// Named counter objects survive `flush table` (verified empirically —
	// it clears chain rules, not standalone objects like counters/sets),
	// unlike an anonymous counter embedded directly in a rule.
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

func AssignScript(a model.Assignment, isFirstOnIP bool, h Handles) (string, error)
    AssignScript builds the incremental add-script for one new assignment.
    isFirstOnIP is true when a.PublicIP has no other assignment yet — a fresh IP
    needs its own ingress-counter rule + managed_ips element; a port assignment
    sharing an already-assigned IP needs neither (its first assignment already
    added them).

func Backup(dir string) (path string, err error)
    Backup snapshots the current live state of both purwabaya tables — the
    verbatim `nft list table` output, not our own re-render — to a timestamped
    file under dir, and returns its path. This is meant to run immediately
    before every real Apply, so a bad change can be rolled back with `nft -f
    <backup>`. If neither table exists yet (fresh install, nothing applied
    so far), it still writes an (empty) marker file rather than erroring,
    so callers can rely on Backup always succeeding when dir is writable.

func BlacklistScript(ip string, e model.ACLEntry, loggingOn bool, h Handles) string
    BlacklistScript builds the incremental add-script for one new blacklist
    ACL entry (1 rule, or 2 for a port-scoped entry — tcp+udp, same as Render's
    blacklistRuleTexts).

func Bootstrap() error
    Bootstrap creates the tables/chains/set skeleton and the one-time catchall
    drop rule if they don't exist yet. Idempotent — safe to call on every
    `serve` startup and defensively before every CLI one-shot mutating command:
    the skeleton statements below are themselves idempotent (nft's `add
    table`/`add chain`/`add set` are create-if- missing), but the catchall rule
    itself must never be added twice (it'd leave two catchalls, and anything
    added after the first one would never be reachable), so this checks for its
    existing handle first via LoadHandles and no-ops if the ruleset is already
    set up.

func CheckSyntax(path string) error
    CheckSyntax validates an nft(8) script with `nft -c -f` (check mode):
    parses and resolves it against the live ruleset but never applies anything.
    Used by WriteDryRun so a bad dry-run preview is flagged immediately rather
    than only discovered on a later real Apply.

func DeassignScript(a model.Assignment, cascaded bool, aclHandles []uint64, h Handles) string
    DeassignScript builds the incremental delete-script for removing one
    assignment. cascaded is true when this was the last assignment on its public
    IP (Manager's existing cascade rule) — in that case the shared per-IP rules
    (ingress counter, syn/fin pipe log, rate-limit if any) and every ACL rule
    handle passed in aclHandles are torn down too, and the IP is removed from
    managed_ips.

func DeleteTables() error
    DeleteTables removes both purwabaya tables entirely (used for a clean
    teardown / test reset). Ignores "no such file" errors so it's safe to call
    when the tables don't exist yet.

func FindAssignmentHandle(id int32) (handle uint64, ok bool, err error)
    FindAssignmentHandle re-reads the live prerouting chain and returns the
    current nft rule handle for the DNAT rule belonging to assignment id.
    Since mutations are incremental now (see incremental.go), an unrelated
    rule's handle is typically stable across a later Apply — only a rule that's
    itself deleted/re-added gets a new one — but that hasn't been hardened into
    a guarantee anywhere in this codebase, so callers should still treat the
    returned handle as informational rather than something to rely on for later
    lookups.

func ListRuleset() (string, error)
    ListRuleset returns `nft list ruleset` output, for debugging/verification.

func LoadCounters() (map[string]IPCounter, error)
    LoadCounters reads per-IP counter values from the live filter table. It
    looks for rules with comments in the format "cnt;ip=<publicIP>" and extracts
    the counter expression values. Returns a map keyed by public IP.

func LoadEgressCounters() (map[int32]IPCounter, error)
    LoadEgressCounters reads the named per-assignment egress counter objects
    (see EgressCounterPrefix in render.go) from the live filter table
    and returns their current packet/byte totals keyed by assignment ID.
    Unlike LoadCounters (an anonymous counter embedded in a rule), these are
    named counter objects that survive `flush table` — see egressCounterRule.
    Both kinds are reset together by ResetAllCounters, the only thing that
    flushes the whole filter table now that mutations are incremental (see
    incremental.go) rather than a full re-render.

func LoggingScript(ip string, enabled bool, rateLimitPPS, rateLimitBurst int, blacklistEntries []model.ACLEntry, h Handles) string
    LoggingScript builds the incremental script for toggling an IP's logging
    flag. The log clause is embedded directly in the rate-limit rule and every
    blacklist rule for that IP (see rateLimitRuleText/ blacklistRuleTexts),
    so toggling it means delete-old+add-new for each of those — still a
    handful of rules bounded by that IP's own ACL count, not a full rewrite.
    rateLimitPPS/rateLimitBurst and blacklistEntries must be the caller's
    already-loaded current settings/ACL for ip (zero pps means no rate-limit
    rule exists, matching ipH.RateLimit == 0).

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

func RateLimitScript(ip string, pps, burst int, loggingOn bool, h Handles) string
    RateLimitScript builds the incremental script for setting/changing an IP's
    rate-limit rule: delete the existing one if any (nft has no "edit rule in
    place" primitive) and insert the new one at the anchor a fresh rate-limit
    rule would use.

func ResetAllCounters() error
    ResetAllCounters zeroes every named counter object in the filter table
    in one `nft reset counters table` command — faster than one `nft reset
    counter` invocation per assignment for a table with many assignments,
    at a deliberate, explicitly-accepted cost: it also resets any other
    counter sharing that table, including the unrelated per-IP ingress counter
    internal/counter reads for its own JSONL output. That was flagged as a real
    behavior change (ingress byte counts will start periodically dropping back
    to zero in sync with billing checkpoints, not stay a continuously-growing
    lifetime total) and accepted anyway — don't revert to the scoped
    per-assignment reset without being asked.

func WhitelistScript(ip string, e model.ACLEntry, h Handles) string
    WhitelistScript builds the incremental add-script for one new (non-auto)
    whitelist ACL entry — always anchored at the very end of that IP's block,
    right before the global catchall, matching Render's ordering.

func WriteDryRun(script string) (path string, err error)
    WriteDryRun writes a proposed script to a temporary .conf file for manual
    review instead of applying it, and validates it with `nft -c -f` (check mode
    — never touches the live ruleset) so a syntax problem surfaces immediately
    rather than silently at the next real Apply. Since mutations are now small,
    targeted add/insert/delete scripts rather than a full-table rebuild (see
    incremental.go), the preview is just that script itself with a short header
    — there's no full ruleset to diff against anymore. The file is always
    written and its path always returned, even when the syntax check fails,
    so the operator has something to open.


TYPES

type AssignmentHandles struct {
	DNAT, SNAT, Accept, Egress uint64
}
    AssignmentHandles carries the current nft rule handles for the small family
    of rules that belong to one assignment. A zero value means that particular
    rule doesn't exist for this assignment (e.g. Accept is 0 for host_block,
    which has no accept-all/port-accept rule).

type Handles struct {
	Catchall     uint64
	ByAssignment map[int32]AssignmentHandles
	ByIP         map[string]IPHandles
	ByACLEntry   map[int32][]uint64 // 1 handle (host-wide) or 2 (tcp+udp port-scoped)
}
    Handles is LoadHandles's full result: every handle Manager's incremental
    mutation path needs, either to delete a rule outright or to anchor a new
    rule's insertion position.

func LoadHandles() (Handles, error)
    LoadHandles reads the live ruleset (same `nft -j list table` calls LoadState
    already makes) and additionally surfaces every rule handle the incremental
    mutation path needs — the DNAT/ACL comments already carry enough to identify
    their owner; SNAT/egress/rate-limit/accept rules carry the tagged comments
    added alongside this (see comment.go), and the fixed catchallComment marks
    the always-last "ip daddr @managed_ips drop" rule. Manager's mutation path
    uses this instead of the older FindAssignmentHandle (still kept as-is for
    billing's best-effort RuleMapping, unrelated to this change) — these handles
    are load-bearing now, not just informational.

type IPCounter struct {
	Packets uint64
	Bytes   uint64
}
    IPCounter holds packet/byte counts for one public IP.

type IPHandles struct {
	IngressCounter uint64
	RateLimit      uint64
	SynLog         uint64 // TCP pipe-open log rule (tagSynLog)
	FinLog         uint64 // TCP pipe-close log rule (tagFinLog)
	FirstAccept    uint64 // earliest accept-all/port-accept rule for this IP
	FirstWhitelist uint64 // earliest non-auto whitelist rule for this IP
}
    IPHandles carries handles for the rules that are shared by every assignment
    on one public IP (ingress counter, rate-limit) plus the two anchors
    used to keep newly-inserted rules in the correct relative order (see
    incremental.go's insertion-anchor table). A zero value means "not present
    yet".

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
