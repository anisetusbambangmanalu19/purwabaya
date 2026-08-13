package nftx

import (
	"fmt"
	"strings"

	"equnix.asia/purwabaya/internal/model"
)

// This file builds the actual nft(8) scripts purwabaya applies: instead
// of flush+rewrite-everything, each function here returns a small script
// — a handful of add/insert/delete statements — for exactly one mutation.
// Manager calls LoadHandles() once for validation/anchoring, then one of
// these, then applyScript. Apply itself (apply.go) doesn't care either
// way — it already accepts any valid nft script, a small delta or a full
// rebuild alike.
//
// Insertion anchors (see handles.go's IPHandles) preserve a fixed per-IP
// rule ordering: ingress-counter, then rate-limit-drop, then blacklist,
// then accept-all/port-accept, then whitelist, then (always last) the
// global catchall drop — the same rule-text builders in render.go
// (ingressCounterRuleText etc.) are used here to keep that ordering and
// exact text consistent. A new rule for an IP that doesn't have a
// later-stage rule yet anchors on whatever the next stage's existing
// handle is, falling back to the catchall — see
// precedeAcceptAnchor/precedeWhitelistAnchor.

func insertBefore(table, chain string, position uint64, ruleText string) string {
	return fmt.Sprintf("insert rule ip %s %s position %d %s\n", table, chain, position, ruleText)
}

func appendRule(table, chain, ruleText string) string {
	return fmt.Sprintf("add rule ip %s %s %s\n", table, chain, ruleText)
}

func deleteRuleByHandle(table, chain string, handle uint64) string {
	return fmt.Sprintf("delete rule ip %s %s handle %d\n", table, chain, handle)
}

// precedeAcceptAnchor is where a new (or replacement) rate-limit or
// blacklist rule for ip must be inserted: before that ip's own
// accept-type rule if one already exists (else it'd be bypassed), else
// before its whitelist rule, else just before the global catchall.
func precedeAcceptAnchor(ipH IPHandles, catchall uint64) uint64 {
	switch {
	case ipH.FirstAccept != 0:
		return ipH.FirstAccept
	case ipH.FirstWhitelist != 0:
		return ipH.FirstWhitelist
	default:
		return catchall
	}
}

// precedeWhitelistAnchor is where a new accept-all/port-accept rule must
// be inserted: before that ip's existing whitelist rule if any, else
// before the catchall.
func precedeWhitelistAnchor(ipH IPHandles, catchall uint64) uint64 {
	if ipH.FirstWhitelist != 0 {
		return ipH.FirstWhitelist
	}
	return catchall
}

// AssignScript builds the incremental add-script for one new assignment.
// isFirstOnIP is true when a.PublicIP has no other assignment yet — a
// fresh IP needs its own ingress-counter rule + managed_ips element; a
// port assignment sharing an already-assigned IP needs neither (its first
// assignment already added them).
func AssignScript(a model.Assignment, isFirstOnIP bool, h Handles) (string, error) {
	dnat, err := dnatRule(a)
	if err != nil {
		return "", err
	}
	snat, err := snatRule(a)
	if err != nil {
		return "", err
	}
	egress, err := egressCounterRule(a)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("add counter ip %s %s%d\n", FilterTable, EgressCounterPrefix, a.ID))
	b.WriteString(appendRule(NatTable, "prerouting", dnat))
	b.WriteString(appendRule(NatTable, "postrouting", snat))
	b.WriteString(appendRule(FilterTable, "outbound", egress))

	ipH := h.ByIP[a.PublicIP]
	if isFirstOnIP {
		b.WriteString(fmt.Sprintf("add element ip %s %s { %s }\n", FilterTable, ManagedSet, a.PublicIP))
		b.WriteString(insertBefore(FilterTable, "inbound", h.Catchall, ingressCounterRuleText(a.PublicIP)))
		b.WriteString(insertBefore(FilterTable, "inbound", h.Catchall, synLogRuleText(a.PublicIP)))
		b.WriteString(insertBefore(FilterTable, "inbound", h.Catchall, finLogRuleText(a.PublicIP)))
	}

	if line := acceptRuleText(a.PublicIP, a); line != "" {
		anchor := precedeWhitelistAnchor(ipH, h.Catchall)
		b.WriteString(insertBefore(FilterTable, "inbound", anchor, line))
	}

	return b.String(), nil
}

// DeassignScript builds the incremental delete-script for removing one
// assignment. cascaded is true when this was the last assignment on its
// public IP (Manager's existing cascade rule) — in that case the shared
// per-IP rules (ingress counter, syn/fin pipe log, rate-limit if any) and
// every ACL rule handle passed in aclHandles are torn down too, and the IP
// is removed from managed_ips.
func DeassignScript(a model.Assignment, cascaded bool, aclHandles []uint64, h Handles) string {
	ah := h.ByAssignment[a.ID]
	var b strings.Builder

	if ah.DNAT != 0 {
		b.WriteString(deleteRuleByHandle(NatTable, "prerouting", ah.DNAT))
	}
	if ah.SNAT != 0 {
		b.WriteString(deleteRuleByHandle(NatTable, "postrouting", ah.SNAT))
	}
	if ah.Accept != 0 {
		b.WriteString(deleteRuleByHandle(FilterTable, "inbound", ah.Accept))
	}
	if ah.Egress != 0 {
		b.WriteString(deleteRuleByHandle(FilterTable, "outbound", ah.Egress))
	}
	b.WriteString(fmt.Sprintf("delete counter ip %s %s%d\n", FilterTable, EgressCounterPrefix, a.ID))

	if cascaded {
		ipH := h.ByIP[a.PublicIP]
		if ipH.RateLimit != 0 {
			b.WriteString(deleteRuleByHandle(FilterTable, "inbound", ipH.RateLimit))
		}
		for _, handle := range aclHandles {
			b.WriteString(deleteRuleByHandle(FilterTable, "inbound", handle))
		}
		if ipH.IngressCounter != 0 {
			b.WriteString(deleteRuleByHandle(FilterTable, "inbound", ipH.IngressCounter))
		}
		if ipH.SynLog != 0 {
			b.WriteString(deleteRuleByHandle(FilterTable, "inbound", ipH.SynLog))
		}
		if ipH.FinLog != 0 {
			b.WriteString(deleteRuleByHandle(FilterTable, "inbound", ipH.FinLog))
		}
		b.WriteString(fmt.Sprintf("delete element ip %s %s { %s }\n", FilterTable, ManagedSet, a.PublicIP))
	}

	return b.String()
}

// BlacklistScript builds the incremental add-script for one new blacklist
// ACL entry (1 rule, or 2 for a port-scoped entry — tcp+udp, same as
// Render's blacklistRuleTexts).
func BlacklistScript(ip string, e model.ACLEntry, loggingOn bool, h Handles) string {
	anchor := precedeAcceptAnchor(h.ByIP[ip], h.Catchall)
	var b strings.Builder
	for _, line := range blacklistRuleTexts(ip, e, loggingOn) {
		b.WriteString(insertBefore(FilterTable, "inbound", anchor, line))
	}
	return b.String()
}

// WhitelistScript builds the incremental add-script for one new (non-auto)
// whitelist ACL entry — always anchored at the very end of that IP's
// block, right before the global catchall, matching Render's ordering.
func WhitelistScript(ip string, e model.ACLEntry, h Handles) string {
	var b strings.Builder
	for _, line := range whitelistRuleTexts(ip, e) {
		b.WriteString(insertBefore(FilterTable, "inbound", h.Catchall, line))
	}
	return b.String()
}

// RateLimitScript builds the incremental script for setting/changing an
// IP's rate-limit rule: delete the existing one if any (nft has no "edit
// rule in place" primitive) and insert the new one at the anchor a fresh
// rate-limit rule would use.
func RateLimitScript(ip string, pps, burst int, loggingOn bool, h Handles) string {
	ipH := h.ByIP[ip]
	var b strings.Builder
	if ipH.RateLimit != 0 {
		b.WriteString(deleteRuleByHandle(FilterTable, "inbound", ipH.RateLimit))
	}
	anchor := precedeAcceptAnchor(ipH, h.Catchall)
	b.WriteString(insertBefore(FilterTable, "inbound", anchor, rateLimitRuleText(ip, pps, burst, loggingOn)))
	return b.String()
}

// LoggingScript builds the incremental script for toggling an IP's
// logging flag. The log clause is embedded directly in the rate-limit
// rule and every blacklist rule for that IP (see rateLimitRuleText/
// blacklistRuleTexts), so toggling it means delete-old+add-new for each
// of those — still a handful of rules bounded by that IP's own ACL count,
// not a full rewrite. rateLimitPPS/rateLimitBurst and blacklistEntries
// must be the caller's already-loaded current settings/ACL for ip (zero
// pps means no rate-limit rule exists, matching ipH.RateLimit == 0).
func LoggingScript(ip string, enabled bool, rateLimitPPS, rateLimitBurst int, blacklistEntries []model.ACLEntry, h Handles) string {
	ipH := h.ByIP[ip]
	anchor := precedeAcceptAnchor(ipH, h.Catchall)
	var b strings.Builder

	if ipH.RateLimit != 0 {
		b.WriteString(deleteRuleByHandle(FilterTable, "inbound", ipH.RateLimit))
		b.WriteString(insertBefore(FilterTable, "inbound", anchor, rateLimitRuleText(ip, rateLimitPPS, rateLimitBurst, enabled)))
	}

	for _, e := range blacklistEntries {
		for _, oldHandle := range h.ByACLEntry[e.ID] {
			b.WriteString(deleteRuleByHandle(FilterTable, "inbound", oldHandle))
		}
		for _, line := range blacklistRuleTexts(ip, e, enabled) {
			b.WriteString(insertBefore(FilterTable, "inbound", anchor, line))
		}
	}

	return b.String()
}
