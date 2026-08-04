// Package nftx renders purwabaya's desired state (assignments, ACL entries,
// per-IP settings) into an nft(8) script, and applies it to the live
// ruleset via `nft -f -`. There is no separate database: the live kernel
// ruleset itself is the only source of truth. App-level metadata that
// can't be reconstructed from a rule's own match/verdict expressions (ID,
// created_at, assignment type/proto, ACL action/auto-created) is packed
// into that rule's nft `comment` field (capped at 128 bytes by the
// kernel), and read back by LoadState via `nft -j list table`. Every
// mutation re-renders the *entire* purwabaya_nat/purwabaya_filter tables from
// scratch and reloads them atomically, so there is never partial or
// inconsistent state to reason about.
package nftx

import (
	"fmt"
	"net"
	"sort"
	"strings"

	"equnix.asia/purwabaya/internal/model"
)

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

// State is everything the renderer needs to produce the full desired
// ruleset. Callers pass the complete, current contents of the store.
type State struct {
	Assignments []model.Assignment
	ACL         []model.ACLEntry
	Settings    []model.IPSettings
}

// Render builds the full nft(8) script for both tables. It re-validates
// every field that ends up embedded in the script text (IPs, ports, proto)
// even though callers should already have validated them — this is the
// last line of defense against script injection before the text is fed to
// `nft -f` as root.
func Render(st State) (string, error) {
	byIP := map[string][]model.Assignment{}
	for _, a := range st.Assignments {
		if err := validateAssignment(a); err != nil {
			return "", err
		}
		byIP[a.PublicIP] = append(byIP[a.PublicIP], a)
	}
	// Sort each IP's assignments once here rather than re-copying+sorting
	// in every chain loop below (prerouting/postrouting/inbound/outbound
	// all need the same by-ID order).
	for ip := range byIP {
		sort.Slice(byIP[ip], func(i, j int) bool { return byIP[ip][i].ID < byIP[ip][j].ID })
	}

	aclByIP := map[string][]model.ACLEntry{}
	for _, e := range st.ACL {
		if err := validateACL(e); err != nil {
			return "", err
		}
		aclByIP[e.PublicIP] = append(aclByIP[e.PublicIP], e)
	}

	settingsByIP := map[string]model.IPSettings{}
	for _, s := range st.Settings {
		if err := validateIP(s.PublicIP); err != nil {
			return "", err
		}
		settingsByIP[s.PublicIP] = s
	}

	var ips []string
	for ip := range byIP {
		ips = append(ips, ip)
	}
	sort.Strings(ips)

	var b strings.Builder

	b.WriteString("add table ip " + NatTable + "\n")
	b.WriteString("add table ip " + FilterTable + "\n")
	b.WriteString("add set ip " + FilterTable + " " + ManagedSet + " { type ipv4_addr ; }\n")
	// Idempotent creation, one named counter per assignment — never
	// flushed/deleted here, so accumulated egress bytes survive every
	// re-render below (see EgressCounterPrefix).
	for _, ip := range ips {
		for _, a := range byIP[ip] {
			b.WriteString(fmt.Sprintf("add counter ip %s %s%d\n", FilterTable, EgressCounterPrefix, a.ID))
		}
	}
	b.WriteString("flush table ip " + NatTable + "\n")
	b.WriteString("flush table ip " + FilterTable + "\n")
	// `flush table` clears rules/chains but NOT set element contents, so
	// the managed_ips set needs an explicit flush or stale IPs survive a
	// full cascade deassign.
	b.WriteString("flush set ip " + FilterTable + " " + ManagedSet + "\n")

	// Delete orphaned egress counters — assignments that existed at some
	// point (so their named counter got created above) but aren't in this
	// desired state anymore (deassigned). Must run after the flushes
	// above: the counter is still referenced by a rule in the live
	// `outbound` chain until flush table clears it, and nft refuses to
	// delete a counter that's still in use.
	existingCounters, err := LoadEgressCounters()
	if err != nil {
		return "", fmt.Errorf("nftx: load existing egress counters: %w", err)
	}
	desiredIDs := map[int32]bool{}
	for _, ip := range ips {
		for _, a := range byIP[ip] {
			desiredIDs[a.ID] = true
		}
	}
	var staleIDs []int32
	for id := range existingCounters {
		if !desiredIDs[id] {
			staleIDs = append(staleIDs, id)
		}
	}
	sort.Slice(staleIDs, func(i, j int) bool { return staleIDs[i] < staleIDs[j] })
	for _, id := range staleIDs {
		b.WriteString(fmt.Sprintf("delete counter ip %s %s%d\n", FilterTable, EgressCounterPrefix, id))
	}
	b.WriteString("\n")

	// --- NAT table: DNAT (prerouting) + SNAT (postrouting) ---
	b.WriteString("table ip " + NatTable + " {\n")
	b.WriteString("\tchain prerouting {\n")
	b.WriteString("\t\ttype nat hook prerouting priority -100;\n")
	for _, ip := range ips {
		for _, a := range byIP[ip] {
			line, err := dnatRule(a)
			if err != nil {
				return "", err
			}
			b.WriteString("\t\t" + line + "\n")
		}
	}
	b.WriteString("\t}\n\n")

	b.WriteString("\tchain postrouting {\n")
	b.WriteString("\t\ttype nat hook postrouting priority 100;\n")
	for _, ip := range ips {
		for _, a := range byIP[ip] {
			line, err := snatRule(a)
			if err != nil {
				return "", err
			}
			b.WriteString("\t\t" + line + "\n")
		}
	}
	b.WriteString("\t}\n")
	b.WriteString("}\n\n")

	// --- Filter table: managed_ips set + inbound chain ---
	b.WriteString("table ip " + FilterTable + " {\n")
	b.WriteString("\tset " + ManagedSet + " {\n")
	b.WriteString("\t\ttype ipv4_addr\n")
	if len(ips) > 0 {
		b.WriteString("\t\telements = { " + strings.Join(ips, ", ") + " }\n")
	}
	b.WriteString("\t}\n\n")

	b.WriteString("\tchain inbound {\n")
	b.WriteString("\t\ttype filter hook prerouting priority -110;\n")

	for _, ip := range ips {
		settings := settingsByIP[ip] // zero value if absent: no rate limit, logging off
		acl := append([]model.ACLEntry(nil), aclByIP[ip]...)
		sort.Slice(acl, func(i, j int) bool { return acl[i].ID < acl[j].ID })
		assignments := byIP[ip]

		b.WriteString(fmt.Sprintf("\t\t# --- %s ---\n", ip))

		// 0. per-IP counter (non-terminating: counts all traffic, continues to next rule)
		b.WriteString("\t\t" + ingressCounterRuleText(ip) + "\n")

		// 0b. per-IP TCP pipe-open/close log (non-terminating, see internal/pipelog)
		b.WriteString("\t\t" + synLogRuleText(ip) + "\n")
		b.WriteString("\t\t" + finLogRuleText(ip) + "\n")

		// 1. rate-limit drop
		if settings.RateLimitPPS > 0 {
			b.WriteString("\t\t" + rateLimitRuleText(ip, settings.RateLimitPPS, settings.RateBurst, settings.LoggingOn) + "\n")
		}

		// 2. blacklist entries (drop)
		for _, e := range acl {
			if e.Action != model.ACLBlacklist {
				continue
			}
			for _, line := range blacklistRuleTexts(ip, e, settings.LoggingOn) {
				b.WriteString("\t\t" + line + "\n")
			}
		}

		// 3. accept-all: host_passthru (whole IP) or per-port auto-whitelist.
		for _, a := range assignments {
			if line := acceptRuleText(ip, a); line != "" {
				b.WriteString("\t\t" + line + "\n")
			}
		}

		// 4. whitelist entries (accept) — excludes the auto-created ones,
		// which are already covered by the per-assignment accept-all above.
		for _, e := range acl {
			if e.Action != model.ACLWhitelist || e.AutoCreated {
				continue
			}
			for _, line := range whitelistRuleTexts(ip, e) {
				b.WriteString("\t\t" + line + "\n")
			}
		}
	}

	// Fixed catchallComment marks this rule so LoadHandles can find its
	// handle directly — the anchor every fresh IP's first rule (and any
	// rule for an IP with nothing else yet) is inserted before.
	b.WriteString("\n\t\t" + catchallRuleText() + "\n")
	b.WriteString("\t}\n\n")

	// Egress billing: one rule per assignment, matching the same pre-SNAT
	// source criteria as its own SNAT rule (snatRule), referencing the
	// named counter declared for it above. Priority 50 runs before
	// purwabaya_nat's postrouting SNAT (100), symmetric to how the
	// ingress counter in `inbound` runs before DNAT (-100 vs -110).
	b.WriteString("\tchain outbound {\n")
	b.WriteString("\t\ttype filter hook postrouting priority 50;\n")
	for _, ip := range ips {
		for _, a := range byIP[ip] {
			line, err := egressCounterRule(a)
			if err != nil {
				return "", err
			}
			b.WriteString("\t\t" + line + "\n")
		}
	}
	b.WriteString("\t}\n")
	b.WriteString("}\n")

	return b.String(), nil
}

// ingressCounterRuleText, synLogRuleText, finLogRuleText, catchallRuleText,
// rateLimitRuleText, blacklistRuleTexts, acceptRuleText and
// whitelistRuleTexts are the shared rule-text builders for the `inbound`
// chain's rule kinds — used by both
// Render (the kept-but-unused-by-default full-rebuild path) and
// incremental.go's targeted add/insert scripts, so the two paths always
// produce byte-for-byte identical, LoadHandles-parseable rule text
// regardless of which one wrote a given rule.

func ingressCounterRuleText(ip string) string {
	return fmt.Sprintf("ip daddr %s counter comment %q", ip, fmt.Sprintf("cnt;ip=%s", ip))
}

// synLogRuleText and finLogRuleText mark the open/close of a TCP "pipe"
// through a managed public IP for internal/pipelog to pick up via
// `journalctl -kf` — the nft log line itself already carries the full
// 5-tuple (SRC=/DST=/SPT=/DPT=), so the prefix stays a short constant
// literal rather than embedding the IP. Both are non-terminating (no
// verdict), same as the ingress counter, so they never affect the
// accept/drop decision.
func synLogRuleText(ip string) string {
	return fmt.Sprintf("ip daddr %s tcp flags & (fin|syn|rst|ack) == syn log prefix \"PWSYN: \" comment %q", ip, encodeIPTaggedComment(tagSynLog, ip))
}

func finLogRuleText(ip string) string {
	return fmt.Sprintf("ip daddr %s tcp flags & (fin) == fin log prefix \"PWFIN: \" comment %q", ip, encodeIPTaggedComment(tagFinLog, ip))
}

func catchallRuleText() string {
	return fmt.Sprintf("ip daddr @%s drop comment %q", ManagedSet, catchallComment)
}

func rateLimitRuleText(ip string, pps, burst int, loggingOn bool) string {
	line := fmt.Sprintf("ip daddr %s limit rate over %d/second burst %d packets", ip, pps, burst)
	if loggingOn {
		line += fmt.Sprintf(" log prefix \"purwabaya:%s: \"", ip)
	}
	line += fmt.Sprintf(" drop comment %q", encodeIPTaggedComment(tagRateLimit, ip))
	return line
}

func blacklistRuleTexts(ip string, e model.ACLEntry, loggingOn bool) []string {
	comment := encodeACLComment(e.ID, e.CreatedAt, e.Action, e.AutoCreated)
	var out []string
	for _, portMatch := range portMatches(e.Port) {
		line := "ip daddr " + ip + matchSource(e.SourceIP) + portMatch
		if loggingOn {
			line += fmt.Sprintf(" log prefix \"purwabaya:%s: \"", ip)
		}
		line += fmt.Sprintf(" drop comment %q", comment)
		out = append(out, line)
	}
	return out
}

func whitelistRuleTexts(ip string, e model.ACLEntry) []string {
	comment := encodeACLComment(e.ID, e.CreatedAt, e.Action, e.AutoCreated)
	var out []string
	for _, portMatch := range portMatches(e.Port) {
		out = append(out, fmt.Sprintf("ip daddr %s%s%s accept comment %q", ip, matchSource(e.SourceIP), portMatch, comment))
	}
	return out
}

// acceptRuleText returns "" for host_block (no accept-all/port-accept rule
// exists for that type).
func acceptRuleText(ip string, a model.Assignment) string {
	comment := encodeTaggedComment(tagAccept, a.ID)
	switch a.Type {
	case model.TypeHostPassthru:
		return fmt.Sprintf("ip daddr %s accept comment %q", ip, comment)
	case model.TypePort:
		return fmt.Sprintf("ip daddr %s%s accept comment %q", ip, protoMatch(a.Proto, a.PublicPort), comment)
	default:
		return ""
	}
}

func matchSource(sourceIP string) string {
	if sourceIP == "" {
		return ""
	}
	return " ip saddr " + sourceIP
}

// portMatches returns the rule-text fragments needed to express a
// port-scoped ACL match. ACLEntry carries no protocol, so a scoped entry
// (port != 0) must be rendered as separate tcp and udp rules to cover both;
// port == 0 means "all ports" and needs no fragment at all.
func portMatches(port int) []string {
	if port == 0 {
		return []string{""}
	}
	return []string{
		fmt.Sprintf(" tcp dport %d", port),
		fmt.Sprintf(" udp dport %d", port),
	}
}

func protoMatch(proto string, port int) string {
	switch proto {
	case "tcp", "udp":
		return fmt.Sprintf(" %s dport %d", proto, port)
	case "icmp":
		return " ip protocol icmp"
	case "any":
		return ""
	default:
		return ""
	}
}

// dnatRule renders the DNAT rule for one assignment. This is the single
// rule LoadState reads back to reconstruct Assignments, so it — and only
// it — carries the id/type/proto comment (the mirrored SNAT rule does not
// need one).
func dnatRule(a model.Assignment) (string, error) {
	comment := encodeAssignmentComment(a.ID, a.CreatedAt, a.Type, a.Proto, a.UserID)
	switch a.Type {
	case model.TypeHostBlock, model.TypeHostPassthru:
		return fmt.Sprintf("ip daddr %s dnat to %s comment %q", a.PublicIP, a.LocalIP, comment), nil
	case model.TypePort:
		switch a.Proto {
		case "tcp", "udp":
			return fmt.Sprintf("ip daddr %s %s dport %d dnat to %s:%d comment %q",
				a.PublicIP, a.Proto, a.PublicPort, a.LocalIP, a.LocalPort, comment), nil
		case "icmp":
			return fmt.Sprintf("ip daddr %s ip protocol icmp dnat to %s comment %q", a.PublicIP, a.LocalIP, comment), nil
		case "any":
			return fmt.Sprintf("ip daddr %s dnat to %s comment %q", a.PublicIP, a.LocalIP, comment), nil
		default:
			return "", fmt.Errorf("nftx: unknown proto %q", a.Proto)
		}
	default:
		return "", fmt.Errorf("nftx: unknown assignment type %q", a.Type)
	}
}

// snatRule renders the SNAT rule mirroring dnatRule for one assignment. It
// carries a minimal tagSNAT comment (id only, unlike dnatRule's richer
// encoding) purely so LoadHandles can find this specific rule's handle by
// decoding its own comment instead of matching on its match expressions.
func snatRule(a model.Assignment) (string, error) {
	comment := encodeTaggedComment(tagSNAT, a.ID)
	switch a.Type {
	case model.TypeHostBlock, model.TypeHostPassthru:
		return fmt.Sprintf("ip saddr %s snat to %s comment %q", a.LocalIP, a.PublicIP, comment), nil
	case model.TypePort:
		switch a.Proto {
		case "tcp", "udp":
			return fmt.Sprintf("ip saddr %s %s sport %d snat to %s comment %q",
				a.LocalIP, a.Proto, a.LocalPort, a.PublicIP, comment), nil
		case "icmp":
			return fmt.Sprintf("ip saddr %s ip protocol icmp snat to %s comment %q", a.LocalIP, a.PublicIP, comment), nil
		case "any":
			return fmt.Sprintf("ip saddr %s snat to %s comment %q", a.LocalIP, a.PublicIP, comment), nil
		default:
			return "", fmt.Errorf("nftx: unknown proto %q", a.Proto)
		}
	default:
		return "", fmt.Errorf("nftx: unknown assignment type %q", a.Type)
	}
}

// egressCounterRule renders the egress-billing rule for one assignment.
// It matches the exact same pre-SNAT source criteria as snatRule, ending
// in a reference to that assignment's named counter object instead of a
// snat verdict, so the counter only ever sees that one assignment's own
// egress traffic.
func egressCounterRule(a model.Assignment) (string, error) {
	counterName := fmt.Sprintf("%s%d", EgressCounterPrefix, a.ID)
	comment := encodeTaggedComment(tagEgress, a.ID)
	switch a.Type {
	case model.TypeHostBlock, model.TypeHostPassthru:
		return fmt.Sprintf("ip saddr %s counter name %q comment %q", a.LocalIP, counterName, comment), nil
	case model.TypePort:
		switch a.Proto {
		case "tcp", "udp":
			return fmt.Sprintf("ip saddr %s %s sport %d counter name %q comment %q",
				a.LocalIP, a.Proto, a.LocalPort, counterName, comment), nil
		case "icmp":
			return fmt.Sprintf("ip saddr %s ip protocol icmp counter name %q comment %q", a.LocalIP, counterName, comment), nil
		case "any":
			return fmt.Sprintf("ip saddr %s counter name %q comment %q", a.LocalIP, counterName, comment), nil
		default:
			return "", fmt.Errorf("nftx: unknown proto %q", a.Proto)
		}
	default:
		return "", fmt.Errorf("nftx: unknown assignment type %q", a.Type)
	}
}

func validateIP(ip string) error {
	if net.ParseIP(ip) == nil {
		return fmt.Errorf("nftx: invalid IP %q", ip)
	}
	return nil
}

func validatePort(port int) error {
	if port < 0 || port > 65535 {
		return fmt.Errorf("nftx: invalid port %d", port)
	}
	return nil
}

func validateProto(proto string) error {
	switch proto {
	case "tcp", "udp", "icmp", "any":
		return nil
	default:
		return fmt.Errorf("nftx: invalid proto %q", proto)
	}
}

func validateAssignment(a model.Assignment) error {
	if err := validateIP(a.PublicIP); err != nil {
		return err
	}
	if err := validateIP(a.LocalIP); err != nil {
		return err
	}
	if err := validatePort(a.PublicPort); err != nil {
		return err
	}
	if err := validatePort(a.LocalPort); err != nil {
		return err
	}
	if a.Type == model.TypePort {
		if err := validateProto(a.Proto); err != nil {
			return err
		}
	}
	return nil
}

func validateACL(e model.ACLEntry) error {
	if err := validateIP(e.PublicIP); err != nil {
		return err
	}
	if e.SourceIP != "" {
		if err := validateIP(e.SourceIP); err != nil {
			return err
		}
	}
	if err := validatePort(e.Port); err != nil {
		return err
	}
	if e.Action != model.ACLWhitelist && e.Action != model.ACLBlacklist {
		return fmt.Errorf("nftx: invalid ACL action %q", e.Action)
	}
	return nil
}
