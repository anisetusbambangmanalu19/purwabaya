// Package nftx builds small nft(8) scripts for purwabaya's desired state
// (assignments, ACL entries, per-IP settings) and applies them to the live
// ruleset via `nft -f -`. There is no separate database: the live kernel
// ruleset itself is the only source of truth. App-level metadata that
// can't be reconstructed from a rule's own match/verdict expressions (ID,
// created_at, assignment type/proto, ACL action/auto-created) is packed
// into that rule's nft `comment` field (capped at 128 bytes by the
// kernel), and read back by LoadState via `nft -j list table`. Every
// mutation is a small, targeted add/insert/delete script for exactly the
// one thing changing (see incremental.go), applied atomically — there is
// never partial or inconsistent state to reason about, even though the
// live tables are no longer flushed and rebuilt from scratch on each
// mutation.
package nftx

import (
	"fmt"

	"equnix.asia/purwabaya/internal/model"
)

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

// State is everything the renderer needs to produce the full desired
// ruleset. Callers pass the complete, current contents of the store.
type State struct {
	Assignments []model.Assignment
	ACL         []model.ACLEntry
	Settings    []model.IPSettings
}

// ingressCounterRuleText, synLogRuleText, finLogRuleText, catchallRuleText,
// rateLimitRuleText, blacklistRuleTexts, acceptRuleText and
// whitelistRuleTexts are the shared rule-text builders for the `inbound`
// chain's rule kinds, used by incremental.go's targeted add/insert
// scripts — kept as small standalone functions (rather than inlined into
// incremental.go) so every caller that needs a given rule kind's exact
// text produces byte-for-byte identical, LoadHandles-parseable output.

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
