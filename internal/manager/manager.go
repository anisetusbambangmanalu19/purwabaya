// Package manager implements nftool's business logic: the 10 functions
// from the brief (assign/deassign, firewall exceptions, rate-limit,
// logging, listing). It owns validation, cascade/redundancy rules, and
// drives nftx: load the current desired-state from the live kernel
// ruleset (nftx.LoadState), mutate it in memory, then render+reload
// (nftx.Render/Apply). There is no separate database — the kernel
// ruleset, via its rule comments, is the single source of truth.
package manager

import (
	"net"
	"sort"
	"sync"
	"time"

	"equnix.asia/nftool/internal/model"
	"equnix.asia/nftool/internal/nftx"
)

type Manager struct {
	mu sync.Mutex
}

func New() *Manager {
	return &Manager{}
}

func (m *Manager) load() (nftx.State, error) {
	st, err := nftx.LoadState()
	if err != nil {
		return nftx.State{}, newErr(ErrInternal, "load state: %v", err)
	}
	return st, nil
}

func (m *Manager) save(st nftx.State) error {
	script, err := nftx.Render(st)
	if err != nil {
		return newErr(ErrInternal, "render ruleset: %v", err)
	}
	if err := nftx.Apply(script); err != nil {
		return newErr(ErrInternal, "apply ruleset: %v", err)
	}
	return nil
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

// --- Assignment ---

func (m *Manager) AssignHostBlock(publicIP, localIP string) (int32, error) {
	return m.assignHost(0, publicIP, localIP, model.TypeHostBlock)
}

func (m *Manager) AssignHostPassthru(publicIP, localIP string) (int32, error) {
	return m.assignHost(0, publicIP, localIP, model.TypeHostPassthru)
}

// AssignHostBlockWithID and AssignHostPassthruWithID apply a mutation with
// a caller-supplied ID instead of generating a fresh one. This exists for
// replica nodes (FR-20): the primary generates the ID once and forwards it
// verbatim so both nodes agree on it.
func (m *Manager) AssignHostBlockWithID(id int32, publicIP, localIP string) (int32, error) {
	return m.assignHost(id, publicIP, localIP, model.TypeHostBlock)
}

func (m *Manager) AssignHostPassthruWithID(id int32, publicIP, localIP string) (int32, error) {
	return m.assignHost(id, publicIP, localIP, model.TypeHostPassthru)
}

func (m *Manager) assignHost(id int32, publicIP, localIP string, typ model.AssignmentType) (int32, error) {
	if err := validateIP(publicIP); err != nil {
		return 0, err
	}
	if err := validateIP(localIP); err != nil {
		return 0, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.load()
	if err != nil {
		return 0, err
	}

	existing := assignmentsByIP(st.Assignments, publicIP)
	if len(existing) > 0 {
		return 0, newErr(ErrConflict, "public IP %s is already assigned (mode %s)", publicIP, modeOf(existing))
	}

	if id == 0 {
		id = nftx.NextID(st)
	}
	st.Assignments = append(st.Assignments, model.Assignment{
		ID:        id,
		Type:      typ,
		PublicIP:  publicIP,
		LocalIP:   localIP,
		CreatedAt: time.Now(),
	})

	if err := m.save(st); err != nil {
		return 0, err
	}
	return id, nil
}

func (m *Manager) AssignPort(publicIP string, publicPort int, localIP string, localPort int, proto string) (int32, error) {
	return m.assignPort(0, publicIP, publicPort, localIP, localPort, proto)
}

// AssignPortWithID applies a mutation with a caller-supplied ID; see
// AssignHostBlockWithID.
func (m *Manager) AssignPortWithID(id int32, publicIP string, publicPort int, localIP string, localPort int, proto string) (int32, error) {
	return m.assignPort(id, publicIP, publicPort, localIP, localPort, proto)
}

func (m *Manager) assignPort(id int32, publicIP string, publicPort int, localIP string, localPort int, proto string) (int32, error) {
	if err := validateIP(publicIP); err != nil {
		return 0, err
	}
	if err := validateIP(localIP); err != nil {
		return 0, err
	}
	if err := validateProto(proto); err != nil {
		return 0, err
	}

	switch proto {
	case "tcp", "udp":
		if err := validatePort(publicPort); err != nil {
			return 0, err
		}
		if err := validatePort(localPort); err != nil {
			return 0, err
		}
	case "icmp", "any":
		if publicPort != 0 || localPort != 0 {
			return 0, newErr(ErrInvalidParam, "public_port/local_port must be 0 for proto %q", proto)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.load()
	if err != nil {
		return 0, err
	}

	existing := assignmentsByIP(st.Assignments, publicIP)
	if mode := modeOf(existing); mode == model.TypeHostBlock || mode == model.TypeHostPassthru {
		return 0, newErr(ErrConflict, "public IP %s is already host-assigned (mode %s); cannot mix with port assignments", publicIP, mode)
	}
	for _, a := range existing {
		if a.PublicPort == publicPort && a.Proto == proto {
			return 0, newErr(ErrConflict, "public IP %s already has a %s port assignment on port %d", publicIP, proto, publicPort)
		}
	}

	now := time.Now()
	if id == 0 {
		id = nftx.NextID(st)
	}
	st.Assignments = append(st.Assignments, model.Assignment{
		ID:         id,
		Type:       model.TypePort,
		PublicIP:   publicIP,
		PublicPort: publicPort,
		LocalIP:    localIP,
		LocalPort:  localPort,
		Proto:      proto,
		CreatedAt:  now,
	})

	// aclID is minted after the assignment above is appended, so NextID
	// sees `id` as the current max and returns id+1 — no collision.
	aclID := nftx.NextID(st)
	st.ACL = append(st.ACL, model.ACLEntry{
		ID:          aclID,
		PublicIP:    publicIP,
		SourceIP:    "",
		Port:        publicPort,
		Action:      model.ACLWhitelist,
		AutoCreated: true,
		CreatedAt:   now,
	})

	if err := m.save(st); err != nil {
		return 0, err
	}
	return id, nil
}

// --- Deassignment ---

// Deassign removes an assignment by ID. It returns whether a full
// public-IP cascade happened (host-type assignments always cascade; a
// port-type assignment cascades only if it was the last assignment left on
// that public IP). The brief's signature is `Deassign(id) error`; the
// `cascaded` bool is additive, needed to fill the HTTP layer's
// `{status, cascaded}` response (FSD §6/§11.2).
func (m *Manager) Deassign(id int32) (cascaded bool, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.load()
	if err != nil {
		return false, err
	}

	idx := -1
	for i, a := range st.Assignments {
		if a.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return false, newErr(ErrNotFound, "assignment %d not found", id)
	}
	a := st.Assignments[idx]
	st.Assignments = append(st.Assignments[:idx], st.Assignments[idx+1:]...)

	switch a.Type {
	case model.TypeHostBlock, model.TypeHostPassthru:
		st.ACL = removeACLByIP(st.ACL, a.PublicIP)
		st.Settings = removeSettingsByIP(st.Settings, a.PublicIP)
		cascaded = true

	case model.TypePort:
		st.ACL = removeACLByIPAndPort(st.ACL, a.PublicIP, a.PublicPort)
		if len(assignmentsByIP(st.Assignments, a.PublicIP)) == 0 {
			st.ACL = removeACLByIP(st.ACL, a.PublicIP)
			st.Settings = removeSettingsByIP(st.Settings, a.PublicIP)
			cascaded = true
		}

	default:
		return false, newErr(ErrInternal, "unknown assignment type %q", a.Type)
	}

	if err := m.save(st); err != nil {
		return false, err
	}
	return cascaded, nil
}

func removeACLByIP(all []model.ACLEntry, publicIP string) []model.ACLEntry {
	out := all[:0]
	for _, e := range all {
		if e.PublicIP != publicIP {
			out = append(out, e)
		}
	}
	return out
}

func removeACLByIPAndPort(all []model.ACLEntry, publicIP string, port int) []model.ACLEntry {
	out := all[:0]
	for _, e := range all {
		if !(e.PublicIP == publicIP && e.Port == port) {
			out = append(out, e)
		}
	}
	return out
}

func removeSettingsByIP(all []model.IPSettings, publicIP string) []model.IPSettings {
	out := all[:0]
	for _, s := range all {
		if s.PublicIP != publicIP {
			out = append(out, s)
		}
	}
	return out
}

// --- Firewall policy ---

func (m *Manager) Whitelist(publicIP, sourceIP string, port int, force bool) (int32, error) {
	return m.whitelist(0, publicIP, sourceIP, port, force)
}

// WhitelistWithID applies a mutation with a caller-supplied ID; see
// AssignHostBlockWithID.
func (m *Manager) WhitelistWithID(id int32, publicIP, sourceIP string, port int, force bool) (int32, error) {
	return m.whitelist(id, publicIP, sourceIP, port, force)
}

func (m *Manager) whitelist(id int32, publicIP, sourceIP string, port int, force bool) (int32, error) {
	if err := validateIP(publicIP); err != nil {
		return 0, err
	}
	if sourceIP != "" {
		if err := validateIP(sourceIP); err != nil {
			return 0, err
		}
	}
	if port != 0 {
		if err := validatePort(port); err != nil {
			return 0, err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.load()
	if err != nil {
		return 0, err
	}

	mode := modeOf(assignmentsByIP(st.Assignments, publicIP))
	if mode == "" {
		return 0, newErr(ErrNotFound, "public IP %s is not managed", publicIP)
	}
	if mode == model.TypeHostPassthru && !force {
		return 0, newErr(ErrRedundantACL, "public IP %s is already passthru (wide open); whitelist is redundant", publicIP)
	}

	if id == 0 {
		id = nftx.NextID(st)
	}
	st.ACL = append(st.ACL, model.ACLEntry{
		ID:        id,
		PublicIP:  publicIP,
		SourceIP:  sourceIP,
		Port:      port,
		Action:    model.ACLWhitelist,
		CreatedAt: time.Now(),
	})

	if err := m.save(st); err != nil {
		return 0, err
	}
	return id, nil
}

func (m *Manager) Blacklist(publicIP, sourceIP string, port int, force bool) (int32, error) {
	return m.blacklist(0, publicIP, sourceIP, port, force)
}

// BlacklistWithID applies a mutation with a caller-supplied ID; see
// AssignHostBlockWithID.
func (m *Manager) BlacklistWithID(id int32, publicIP, sourceIP string, port int, force bool) (int32, error) {
	return m.blacklist(id, publicIP, sourceIP, port, force)
}

func (m *Manager) blacklist(id int32, publicIP, sourceIP string, port int, force bool) (int32, error) {
	if err := validateIP(publicIP); err != nil {
		return 0, err
	}
	if sourceIP != "" {
		if err := validateIP(sourceIP); err != nil {
			return 0, err
		}
	}
	if port != 0 {
		if err := validatePort(port); err != nil {
			return 0, err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.load()
	if err != nil {
		return 0, err
	}

	mode := modeOf(assignmentsByIP(st.Assignments, publicIP))
	if mode == "" {
		return 0, newErr(ErrNotFound, "public IP %s is not managed", publicIP)
	}

	if mode == model.TypeHostBlock && !force {
		if !hasRelatedWhitelist(aclByIP(st.ACL, publicIP), port) {
			return 0, newErr(ErrRedundantACL, "public IP %s is already block-default with no matching whitelist exception; blacklist is redundant", publicIP)
		}
	}
	// mode == TypePort (auto-whitelisted) and mode == TypeHostPassthru are
	// always allowed — narrowing a port, or narrowing passthru, is the
	// normal/expected use of blacklist (§3 redundancy rule).

	if id == 0 {
		id = nftx.NextID(st)
	}
	st.ACL = append(st.ACL, model.ACLEntry{
		ID:        id,
		PublicIP:  publicIP,
		SourceIP:  sourceIP,
		Port:      port,
		Action:    model.ACLBlacklist,
		CreatedAt: time.Now(),
	})

	if err := m.save(st); err != nil {
		return 0, err
	}
	return id, nil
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

func (m *Manager) SetRateLimit(publicIP string, ratePerSecond, burst int) error {
	if err := validateIP(publicIP); err != nil {
		return err
	}
	if ratePerSecond <= 0 {
		return newErr(ErrInvalidParam, "rate must be > 0 pps")
	}
	if burst < 0 {
		return newErr(ErrInvalidParam, "burst must be >= 0")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.load()
	if err != nil {
		return err
	}
	if len(assignmentsByIP(st.Assignments, publicIP)) == 0 {
		return newErr(ErrNotFound, "public IP %s is not managed", publicIP)
	}

	st.Settings = upsertSettings(st.Settings, publicIP, func(s *model.IPSettings) {
		s.RateLimitPPS = ratePerSecond
		s.RateBurst = burst
	})

	return m.save(st)
}

func (m *Manager) EnableLogging(publicIP string, enabled bool) error {
	if err := validateIP(publicIP); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	st, err := m.load()
	if err != nil {
		return err
	}
	if len(assignmentsByIP(st.Assignments, publicIP)) == 0 {
		return newErr(ErrNotFound, "public IP %s is not managed", publicIP)
	}

	st.Settings = upsertSettings(st.Settings, publicIP, func(s *model.IPSettings) {
		s.LoggingOn = enabled
	})

	return m.save(st)
}

func upsertSettings(all []model.IPSettings, publicIP string, mutate func(*model.IPSettings)) []model.IPSettings {
	for i := range all {
		if all[i].PublicIP == publicIP {
			mutate(&all[i])
			return all
		}
	}
	s := model.IPSettings{PublicIP: publicIP}
	mutate(&s)
	return append(all, s)
}
