// Package manager implements purwabaya's business logic: the 10 functions
// from the brief (assign/deassign, firewall exceptions, rate-limit,
// logging, listing). It owns validation, cascade/redundancy rules, and
// drives nftx: load the current desired-state from the live kernel
// ruleset (nftx.LoadState/LoadHandles), then apply a small, targeted
// add/insert/delete script for exactly the one thing that changed
// (nftx.AssignScript/DeassignScript/BlacklistScript/WhitelistScript/
// RateLimitScript/LoggingScript) via nftx.Apply. There is no separate
// database — the kernel ruleset, via its rule comments, is the single
// source of truth.
package manager

import (
	"net"
	"sort"
	"sync"
	"time"

	"equnix.asia/purwabaya/internal/ipalias"
	"equnix.asia/purwabaya/internal/model"
	"equnix.asia/purwabaya/internal/nftx"
)

type Manager struct {
	mu        sync.Mutex
	backupDir string
	wanIface  string
}

func New() *Manager {
	return &Manager{backupDir: nftx.DefaultBackupDir}
}

// SetBackupDir overrides where Backup snapshots go before every real
// apply (see applyScript). Call this once during startup, before any
// concurrent use of the Manager (CLI dispatch / HTTP serving begins) —
// backupDir is read without locking, same as any other one-time process
// config.
func (m *Manager) SetBackupDir(dir string) {
	m.backupDir = dir
}

// SetWANIface enables aliasing a public IP onto a local interface
// (BR-08 override, opt-in): once set, assign/deassign will run
// `ip addr add`/`del` on this interface alongside their nftables mutation.
// Call this once during startup, before any concurrent use of the Manager
// — wanIface is read without locking, same as backupDir. Leave unset (the
// default) to keep today's behavior: purwabaya never touches interfaces.
func (m *Manager) SetWANIface(iface string) {
	m.wanIface = iface
}

func (m *Manager) load() (nftx.State, error) {
	st, err := nftx.LoadState()
	if err != nil {
		return nftx.State{}, newErr(ErrInternal, "load state: %v", err)
	}
	return st, nil
}

// loadForMutation is the read side every mutation starts with: Bootstrap
// idempotently creates the tables/chains/set/catchall rule the very first
// time (a no-op every time after), then State (for validation/cascade
// logic, unchanged from before) and Handles (the rule handles the
// incremental scripts in nftx/incremental.go need to anchor inserts and
// locate deletes) are read — two separate `nft -j list table` calls
// rather than one combined read, a deliberate simplicity-over-micro-
// optimization tradeoff: the read side was never the expensive part (the
// full flush+rebuild WRITE was), so doubling it is a fine price for
// keeping LoadState/LoadHandles as two independent, easier-to-reason-
// about parsers over the same JSON.
func (m *Manager) loadForMutation() (nftx.State, nftx.Handles, error) {
	if err := nftx.Bootstrap(); err != nil {
		return nftx.State{}, nftx.Handles{}, newErr(ErrInternal, "bootstrap: %v", err)
	}
	st, err := m.load()
	if err != nil {
		return nftx.State{}, nftx.Handles{}, err
	}
	h, err := nftx.LoadHandles()
	if err != nil {
		return nftx.State{}, nftx.Handles{}, newErr(ErrInternal, "load handles: %v", err)
	}
	return st, h, nil
}

// applyScript is the write side every mutation ends with: a small,
// pre-built nft(8) script (a handful of add/insert/delete statements from
// nftx/incremental.go) instead of Render's full-table rebuild. Real
// applies are still preceded by a snapshot of the current live state to
// backupDir (nftx.Backup) — if that snapshot fails, the apply is refused
// rather than proceeding unbacked-up, unchanged from before. In dry-run
// mode nothing is applied — the script is written to a temp .conf file
// and syntax-checked (never touching the live ruleset), and its path is
// returned so the caller can review it before repeating the same call
// without dryRun.
func (m *Manager) applyScript(script string, dryRun bool) (dryRunPath string, err error) {
	if dryRun {
		path, err := nftx.WriteDryRun(script)
		if err != nil {
			return path, newErr(ErrInternal, "%v", err)
		}
		return path, nil
	}
	if _, err := nftx.Backup(m.backupDir); err != nil {
		return "", newErr(ErrInternal, "backup before apply failed, refusing to apply: %v", err)
	}
	if err := nftx.Apply(script); err != nil {
		return "", newErr(ErrInternal, "apply ruleset: %v", err)
	}
	return "", nil
}

func validateIP(ip string) error {
	if net.ParseIP(ip) == nil {
		return newErr(ErrInvalidParam, "invalid IP %q", ip)
	}
	return nil
}

func validatePort(port int) error {
	if port < 1 || port > 65535 {
		return newErr(ErrInvalidParam, "invalid port %d (must be 1-65535)", port)
	}
	return nil
}

func validateProto(proto string) error {
	switch proto {
	case "tcp", "udp", "icmp", "any":
		return nil
	default:
		return newErr(ErrInvalidParam, "invalid proto %q (must be tcp/udp/icmp/any)", proto)
	}
}

// modeOf derives the effective assignment mode for a group of assignments
// belonging to the same public IP. Empty means the IP has no assignment at
// all (unmanaged).
func modeOf(assignments []model.Assignment) model.AssignmentType {
	for _, a := range assignments {
		if a.Type == model.TypeHostBlock || a.Type == model.TypeHostPassthru {
			return a.Type
		}
	}
	if len(assignments) > 0 {
		return model.TypePort
	}
	return ""
}

func assignmentsByIP(all []model.Assignment, publicIP string) []model.Assignment {
	var out []model.Assignment
	for _, a := range all {
		if a.PublicIP == publicIP {
			out = append(out, a)
		}
	}
	return out
}

func aclByIP(all []model.ACLEntry, publicIP string) []model.ACLEntry {
	var out []model.ACLEntry
	for _, e := range all {
		if e.PublicIP == publicIP {
			out = append(out, e)
		}
	}
	return out
}

func settingsForIP(all []model.IPSettings, publicIP string) model.IPSettings {
	for _, s := range all {
		if s.PublicIP == publicIP {
			return s
		}
	}
	return model.IPSettings{PublicIP: publicIP}
}

// --- Assignment ---

func (m *Manager) AssignHostBlock(publicIP, localIP string, userID int32, dryRun bool) (int32, string, error) {
	return m.assignHost(0, publicIP, localIP, userID, model.TypeHostBlock, dryRun)
}

func (m *Manager) AssignHostPassthru(publicIP, localIP string, userID int32, dryRun bool) (int32, string, error) {
	return m.assignHost(0, publicIP, localIP, userID, model.TypeHostPassthru, dryRun)
}

// AssignHostBlockWithID and AssignHostPassthruWithID apply a mutation with
// a caller-supplied ID instead of generating a fresh one. This exists for
// replica nodes (FR-20): the primary generates the ID once and forwards it
// verbatim so both nodes agree on it.
func (m *Manager) AssignHostBlockWithID(id int32, publicIP, localIP string, userID int32, dryRun bool) (int32, string, error) {
	return m.assignHost(id, publicIP, localIP, userID, model.TypeHostBlock, dryRun)
}

func (m *Manager) AssignHostPassthruWithID(id int32, publicIP, localIP string, userID int32, dryRun bool) (int32, string, error) {
	return m.assignHost(id, publicIP, localIP, userID, model.TypeHostPassthru, dryRun)
}

func (m *Manager) assignHost(id int32, publicIP, localIP string, userID int32, typ model.AssignmentType, dryRun bool) (int32, string, error) {
	if err := validateIP(publicIP); err != nil {
		return 0, "", err
	}
	if err := validateIP(localIP); err != nil {
		return 0, "", err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, h, err := m.loadForMutation()
	if err != nil {
		return 0, "", err
	}

	existing := assignmentsByIP(st.Assignments, publicIP)
	if len(existing) > 0 {
		return 0, "", newErr(ErrConflict, "public IP %s is already assigned (mode %s)", publicIP, modeOf(existing))
	}

	if id == 0 {
		id = nftx.NextID(st)
	}
	a := model.Assignment{
		ID:        id,
		Type:      typ,
		PublicIP:  publicIP,
		LocalIP:   localIP,
		UserID:    userID,
		CreatedAt: time.Now(),
	}

	script, err := nftx.AssignScript(a, true, h)
	if err != nil {
		return 0, "", newErr(ErrInternal, "render assign script: %v", err)
	}

	dryRunPath, err := m.applyScript(script, dryRun)
	if err != nil {
		return 0, dryRunPath, err
	}
	if m.wanIface != "" && !dryRun {
		if err := ipalias.AddAlias(m.wanIface, publicIP); err != nil {
			return 0, dryRunPath, newErr(ErrInternal, "assignment applied but interface alias failed: %v", err)
		}
	}
	return id, dryRunPath, nil
}

func (m *Manager) AssignPort(publicIP string, publicPort int, localIP string, localPort int, proto string, userID int32, dryRun bool) (int32, string, error) {
	return m.assignPort(0, publicIP, publicPort, localIP, localPort, proto, userID, dryRun)
}

// AssignPortWithID applies a mutation with a caller-supplied ID; see
// AssignHostBlockWithID.
func (m *Manager) AssignPortWithID(id int32, publicIP string, publicPort int, localIP string, localPort int, proto string, userID int32, dryRun bool) (int32, string, error) {
	return m.assignPort(id, publicIP, publicPort, localIP, localPort, proto, userID, dryRun)
}

func (m *Manager) assignPort(id int32, publicIP string, publicPort int, localIP string, localPort int, proto string, userID int32, dryRun bool) (int32, string, error) {
	if err := validateIP(publicIP); err != nil {
		return 0, "", err
	}
	if err := validateIP(localIP); err != nil {
		return 0, "", err
	}
	if err := validateProto(proto); err != nil {
		return 0, "", err
	}

	switch proto {
	case "tcp", "udp":
		if err := validatePort(publicPort); err != nil {
			return 0, "", err
		}
		if err := validatePort(localPort); err != nil {
			return 0, "", err
		}
	case "icmp", "any":
		if publicPort != 0 || localPort != 0 {
			return 0, "", newErr(ErrInvalidParam, "public_port/local_port must be 0 for proto %q", proto)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, h, err := m.loadForMutation()
	if err != nil {
		return 0, "", err
	}

	existing := assignmentsByIP(st.Assignments, publicIP)
	if mode := modeOf(existing); mode == model.TypeHostBlock || mode == model.TypeHostPassthru {
		return 0, "", newErr(ErrConflict, "public IP %s is already host-assigned (mode %s); cannot mix with port assignments", publicIP, mode)
	}
	for _, a := range existing {
		if a.PublicPort == publicPort && a.Proto == proto {
			return 0, "", newErr(ErrConflict, "public IP %s already has a %s port assignment on port %d", publicIP, proto, publicPort)
		}
	}

	if id == 0 {
		id = nftx.NextID(st)
	}
	a := model.Assignment{
		ID:         id,
		Type:       model.TypePort,
		PublicIP:   publicIP,
		PublicPort: publicPort,
		LocalIP:    localIP,
		LocalPort:  localPort,
		Proto:      proto,
		UserID:     userID,
		CreatedAt:  time.Now(),
	}

	// The brief's auto-created whitelist ACL entry for this port is
	// intentionally not created here: Render's whitelist rendering has
	// always explicitly excluded AutoCreated entries (already covered by
	// the port's own accept rule, see acceptRuleText), and LoadState only
	// ever reconstructs ACL entries from a commented rule — since no rule
	// carries one for this entry, it was never persisted or observable
	// past the single call that created it. Dead weight kept out of this
	// rewrite; unrelated to the incremental-vs-flush change itself.

	isFirstOnIP := len(existing) == 0
	script, err := nftx.AssignScript(a, isFirstOnIP, h)
	if err != nil {
		return 0, "", newErr(ErrInternal, "render assign script: %v", err)
	}

	dryRunPath, err := m.applyScript(script, dryRun)
	if err != nil {
		return 0, dryRunPath, err
	}
	if isFirstOnIP && m.wanIface != "" && !dryRun {
		if err := ipalias.AddAlias(m.wanIface, publicIP); err != nil {
			return 0, dryRunPath, newErr(ErrInternal, "assignment applied but interface alias failed: %v", err)
		}
	}
	return id, dryRunPath, nil
}

// --- Deassignment ---

// Deassign removes an assignment by ID. It returns whether a full
// public-IP cascade happened (host-type assignments always cascade; a
// port-type assignment cascades only if it was the last assignment left on
// that public IP). The brief's signature is `Deassign(id) error`; the
// `cascaded` bool and `dryRunPath` are additive (FSD §6/§11.2, and dry-run
// preview support).
func (m *Manager) Deassign(id int32, dryRun bool) (cascaded bool, dryRunPath string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	st, h, err := m.loadForMutation()
	if err != nil {
		return false, "", err
	}

	idx := -1
	for i, a := range st.Assignments {
		if a.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return false, "", newErr(ErrNotFound, "assignment %d not found", id)
	}
	a := st.Assignments[idx]

	// aclHandles collects every ACL rule handle that needs deleting
	// alongside this assignment — the exact same set removeACLByIP/
	// removeACLByIPAndPort used to strip from the in-memory array before
	// a full re-render.
	var aclHandles []uint64

	switch a.Type {
	case model.TypeHostBlock, model.TypeHostPassthru:
		cascaded = true
		for _, e := range aclByIP(st.ACL, a.PublicIP) {
			aclHandles = append(aclHandles, h.ByACLEntry[e.ID]...)
		}

	case model.TypePort:
		remaining := 0
		for _, other := range st.Assignments {
			if other.ID != id && other.PublicIP == a.PublicIP {
				remaining++
			}
		}
		if remaining == 0 {
			cascaded = true
			for _, e := range aclByIP(st.ACL, a.PublicIP) {
				aclHandles = append(aclHandles, h.ByACLEntry[e.ID]...)
			}
		} else {
			// Partial cascade: only this assignment's own port-scoped ACL
			// entries go away; entries for the IP as a whole, or other
			// ports on it, survive.
			for _, e := range st.ACL {
				if e.PublicIP == a.PublicIP && e.Port == a.PublicPort {
					aclHandles = append(aclHandles, h.ByACLEntry[e.ID]...)
				}
			}
		}

	default:
		return false, "", newErr(ErrInternal, "unknown assignment type %q", a.Type)
	}

	script := nftx.DeassignScript(a, cascaded, aclHandles, h)

	dryRunPath, err = m.applyScript(script, dryRun)
	if err != nil {
		return false, dryRunPath, err
	}
	if cascaded && m.wanIface != "" && !dryRun {
		if err := ipalias.DelAlias(m.wanIface, a.PublicIP); err != nil {
			return cascaded, dryRunPath, newErr(ErrInternal, "deassignment applied but interface alias removal failed: %v", err)
		}
	}
	return cascaded, dryRunPath, nil
}

// --- Firewall policy ---

func (m *Manager) Whitelist(publicIP, sourceIP string, port int, force bool, dryRun bool) (int32, string, error) {
	return m.whitelist(0, publicIP, sourceIP, port, force, dryRun)
}

// WhitelistWithID applies a mutation with a caller-supplied ID; see
// AssignHostBlockWithID.
func (m *Manager) WhitelistWithID(id int32, publicIP, sourceIP string, port int, force bool, dryRun bool) (int32, string, error) {
	return m.whitelist(id, publicIP, sourceIP, port, force, dryRun)
}

func (m *Manager) whitelist(id int32, publicIP, sourceIP string, port int, force bool, dryRun bool) (int32, string, error) {
	if err := validateIP(publicIP); err != nil {
		return 0, "", err
	}
	if sourceIP != "" {
		if err := validateIP(sourceIP); err != nil {
			return 0, "", err
		}
	}
	if port != 0 {
		if err := validatePort(port); err != nil {
			return 0, "", err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, h, err := m.loadForMutation()
	if err != nil {
		return 0, "", err
	}

	mode := modeOf(assignmentsByIP(st.Assignments, publicIP))
	if mode == "" {
		return 0, "", newErr(ErrNotFound, "public IP %s is not managed", publicIP)
	}
	if mode == model.TypeHostPassthru && !force {
		return 0, "", newErr(ErrRedundantACL, "public IP %s is already passthru (wide open); whitelist is redundant", publicIP)
	}

	if id == 0 {
		id = nftx.NextID(st)
	}
	e := model.ACLEntry{
		ID:        id,
		PublicIP:  publicIP,
		SourceIP:  sourceIP,
		Port:      port,
		Action:    model.ACLWhitelist,
		CreatedAt: time.Now(),
	}

	script := nftx.WhitelistScript(publicIP, e, h)

	dryRunPath, err := m.applyScript(script, dryRun)
	if err != nil {
		return 0, dryRunPath, err
	}
	return id, dryRunPath, nil
}

func (m *Manager) Blacklist(publicIP, sourceIP string, port int, force bool, dryRun bool) (int32, string, error) {
	return m.blacklist(0, publicIP, sourceIP, port, force, dryRun)
}

// BlacklistWithID applies a mutation with a caller-supplied ID; see
// AssignHostBlockWithID.
func (m *Manager) BlacklistWithID(id int32, publicIP, sourceIP string, port int, force bool, dryRun bool) (int32, string, error) {
	return m.blacklist(id, publicIP, sourceIP, port, force, dryRun)
}

func (m *Manager) blacklist(id int32, publicIP, sourceIP string, port int, force bool, dryRun bool) (int32, string, error) {
	if err := validateIP(publicIP); err != nil {
		return 0, "", err
	}
	if sourceIP != "" {
		if err := validateIP(sourceIP); err != nil {
			return 0, "", err
		}
	}
	if port != 0 {
		if err := validatePort(port); err != nil {
			return 0, "", err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, h, err := m.loadForMutation()
	if err != nil {
		return 0, "", err
	}

	mode := modeOf(assignmentsByIP(st.Assignments, publicIP))
	if mode == "" {
		return 0, "", newErr(ErrNotFound, "public IP %s is not managed", publicIP)
	}

	if mode == model.TypeHostBlock && !force {
		if !hasRelatedWhitelist(aclByIP(st.ACL, publicIP), port) {
			return 0, "", newErr(ErrRedundantACL, "public IP %s is already block-default with no matching whitelist exception; blacklist is redundant", publicIP)
		}
	}
	// mode == TypePort (auto-whitelisted) and mode == TypeHostPassthru are
	// always allowed — narrowing a port, or narrowing passthru, is the
	// normal/expected use of blacklist (§3 redundancy rule).

	if id == 0 {
		id = nftx.NextID(st)
	}
	e := model.ACLEntry{
		ID:        id,
		PublicIP:  publicIP,
		SourceIP:  sourceIP,
		Port:      port,
		Action:    model.ACLBlacklist,
		CreatedAt: time.Now(),
	}

	loggingOn := settingsForIP(st.Settings, publicIP).LoggingOn
	script := nftx.BlacklistScript(publicIP, e, loggingOn, h)

	dryRunPath, err := m.applyScript(script, dryRun)
	if err != nil {
		return 0, dryRunPath, err
	}
	return id, dryRunPath, nil
}

// hasRelatedWhitelist reports whether a host_block IP has a whitelist
// exception that a new blacklist at `port` would actually be narrowing
// (a blanket whitelist, or one scoped to the same port).
func hasRelatedWhitelist(acl []model.ACLEntry, port int) bool {
	for _, e := range acl {
		if e.Action != model.ACLWhitelist {
			continue
		}
		if e.Port == 0 || e.Port == port {
			return true
		}
	}
	return false
}

// --- Read-only listing ---

func (m *Manager) GetFirewallList(publicIP string) ([]model.ACLEntry, error) {
	if err := validateIP(publicIP); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.load()
	if err != nil {
		return nil, err
	}
	entries := aclByIP(st.ACL, publicIP)
	sort.Slice(entries, func(i, j int) bool { return entries[i].CreatedAt.Before(entries[j].CreatedAt) })
	return entries, nil
}

func (m *Manager) GetAssignedIPs() ([]model.AssignedIPSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.load()
	if err != nil {
		return nil, err
	}

	byIP := map[string][]model.Assignment{}
	var ips []string
	for _, a := range st.Assignments {
		if _, ok := byIP[a.PublicIP]; !ok {
			ips = append(ips, a.PublicIP)
		}
		byIP[a.PublicIP] = append(byIP[a.PublicIP], a)
	}
	sort.Strings(ips)

	settingsByIP := map[string]model.IPSettings{}
	for _, s := range st.Settings {
		settingsByIP[s.PublicIP] = s
	}

	out := make([]model.AssignedIPSummary, 0, len(ips))
	for _, ip := range ips {
		settings, found := settingsByIP[ip]
		if !found {
			settings = model.IPSettings{PublicIP: ip}
		}
		group := byIP[ip]
		sort.Slice(group, func(i, j int) bool { return group[i].CreatedAt.Before(group[j].CreatedAt) })
		out = append(out, model.AssignedIPSummary{
			PublicIP:    ip,
			Mode:        modeOf(group),
			Assignments: group,
			Settings:    settings,
		})
	}
	return out, nil
}

// --- Rate limiting & logging ---

func (m *Manager) SetRateLimit(publicIP string, ratePerSecond, burst int, dryRun bool) (string, error) {
	if err := validateIP(publicIP); err != nil {
		return "", err
	}
	if ratePerSecond <= 0 {
		return "", newErr(ErrInvalidParam, "rate must be > 0 pps")
	}
	if burst < 0 {
		return "", newErr(ErrInvalidParam, "burst must be >= 0")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, h, err := m.loadForMutation()
	if err != nil {
		return "", err
	}
	if len(assignmentsByIP(st.Assignments, publicIP)) == 0 {
		return "", newErr(ErrNotFound, "public IP %s is not managed", publicIP)
	}

	loggingOn := settingsForIP(st.Settings, publicIP).LoggingOn
	script := nftx.RateLimitScript(publicIP, ratePerSecond, burst, loggingOn, h)

	return m.applyScript(script, dryRun)
}

func (m *Manager) EnableLogging(publicIP string, enabled bool, dryRun bool) (string, error) {
	if err := validateIP(publicIP); err != nil {
		return "", err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, h, err := m.loadForMutation()
	if err != nil {
		return "", err
	}
	if len(assignmentsByIP(st.Assignments, publicIP)) == 0 {
		return "", newErr(ErrNotFound, "public IP %s is not managed", publicIP)
	}

	settings := settingsForIP(st.Settings, publicIP)
	var blacklistEntries []model.ACLEntry
	for _, e := range aclByIP(st.ACL, publicIP) {
		if e.Action == model.ACLBlacklist {
			blacklistEntries = append(blacklistEntries, e)
		}
	}

	script := nftx.LoggingScript(publicIP, enabled, settings.RateLimitPPS, settings.RateBurst, blacklistEntries, h)

	return m.applyScript(script, dryRun)
}
