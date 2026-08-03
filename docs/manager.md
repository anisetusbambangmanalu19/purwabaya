# equnix.asia/purwabaya/internal/manager

```text
package manager // import "equnix.asia/purwabaya/internal/manager"

Package manager implements purwabaya's business logic: the 10 functions from
the brief (assign/deassign, firewall exceptions, rate-limit, logging, listing).
It owns validation, cascade/redundancy rules, and drives nftx: load the current
desired-state from the live kernel ruleset (nftx.LoadState/LoadHandles),
then apply a small, targeted add/insert/delete script for exactly the one thing
that changed (nftx.AssignScript/DeassignScript/BlacklistScript/WhitelistScript/
RateLimitScript/LoggingScript) via nftx.Apply. There is no separate database —
the kernel ruleset, via its rule comments, is the single source of truth.

TYPES

type AppError struct {
	Code    ErrCode
	Message string
}
    AppError carries a machine-readable Code alongside a human Message, so the
    HTTP layer can map it to a status code in one place instead of duplicating
    that logic per handler.

func (e *AppError) Error() string

type ErrCode string

const (
	ErrInvalidParam ErrCode = "ERR_INVALID_PARAM"
	ErrNotFound     ErrCode = "ERR_NOT_FOUND"
	ErrRedundantACL ErrCode = "ERR_REDUNDANT_ACL"
	ErrConflict     ErrCode = "ERR_CONFLICT"
	ErrInternal     ErrCode = "ERR_INTERNAL"
)
type Manager struct {
	// Has unexported fields.
}

func New() *Manager

func (m *Manager) AssignHostBlock(publicIP, localIP string, userID int32, dryRun bool) (int32, string, error)

func (m *Manager) AssignHostBlockWithID(id int32, publicIP, localIP string, userID int32, dryRun bool) (int32, string, error)
    AssignHostBlockWithID and AssignHostPassthruWithID apply a mutation with
    a caller-supplied ID instead of generating a fresh one. This exists for
    replica nodes (FR-20): the primary generates the ID once and forwards it
    verbatim so both nodes agree on it.

func (m *Manager) AssignHostPassthru(publicIP, localIP string, userID int32, dryRun bool) (int32, string, error)

func (m *Manager) AssignHostPassthruWithID(id int32, publicIP, localIP string, userID int32, dryRun bool) (int32, string, error)

func (m *Manager) AssignPort(publicIP string, publicPort int, localIP string, localPort int, proto string, userID int32, dryRun bool) (int32, string, error)

func (m *Manager) AssignPortWithID(id int32, publicIP string, publicPort int, localIP string, localPort int, proto string, userID int32, dryRun bool) (int32, string, error)
    AssignPortWithID applies a mutation with a caller-supplied ID; see
    AssignHostBlockWithID.

func (m *Manager) Blacklist(publicIP, sourceIP string, port int, force bool, dryRun bool) (int32, string, error)

func (m *Manager) BlacklistWithID(id int32, publicIP, sourceIP string, port int, force bool, dryRun bool) (int32, string, error)
    BlacklistWithID applies a mutation with a caller-supplied ID; see
    AssignHostBlockWithID.

func (m *Manager) Deassign(id int32, dryRun bool) (cascaded bool, dryRunPath string, err error)
    Deassign removes an assignment by ID. It returns whether a full public-IP
    cascade happened (host-type assignments always cascade; a port-type
    assignment cascades only if it was the last assignment left on that public
    IP). The brief's signature is `Deassign(id) error`; the `cascaded` bool and
    `dryRunPath` are additive (FSD §6/§11.2, and dry-run preview support).

func (m *Manager) EnableLogging(publicIP string, enabled bool, dryRun bool) (string, error)

func (m *Manager) GetAssignedIPs() ([]model.AssignedIPSummary, error)

func (m *Manager) GetFirewallList(publicIP string) ([]model.ACLEntry, error)

func (m *Manager) SetBackupDir(dir string)
    SetBackupDir overrides where Backup snapshots go before every real apply
    (see applyScript). Call this once during startup, before any concurrent
    use of the Manager (CLI dispatch / HTTP serving begins) — backupDir is read
    without locking, same as any other one-time process config.

func (m *Manager) SetRateLimit(publicIP string, ratePerSecond, burst int, dryRun bool) (string, error)

func (m *Manager) SetWANIface(iface string)
    SetWANIface enables aliasing a public IP onto a local interface (BR-08
    override, opt-in): once set, assign/deassign will run `ip addr add`/`del`
    on this interface alongside their nftables mutation. Call this once during
    startup, before any concurrent use of the Manager — wanIface is read without
    locking, same as backupDir. Leave unset (the default) to keep today's
    behavior: purwabaya never touches interfaces.

func (m *Manager) Whitelist(publicIP, sourceIP string, port int, force bool, dryRun bool) (int32, string, error)

func (m *Manager) WhitelistWithID(id int32, publicIP, sourceIP string, port int, force bool, dryRun bool) (int32, string, error)
    WhitelistWithID applies a mutation with a caller-supplied ID; see
    AssignHostBlockWithID.

```
