package nftx

import "equnix.asia/purwabaya/internal/model"

// AssignmentHandles carries the current nft rule handles for the small
// family of rules that belong to one assignment. A zero value means that
// particular rule doesn't exist for this assignment (e.g. Accept is 0 for
// host_block, which has no accept-all/port-accept rule).
type AssignmentHandles struct {
	DNAT, SNAT, Accept, Egress uint64
}

// IPHandles carries handles for the rules that are shared by every
// assignment on one public IP (ingress counter, rate-limit) plus the two
// anchors used to keep newly-inserted rules in the correct relative order
// (see incremental.go's insertion-anchor table). A zero value means "not
// present yet".
type IPHandles struct {
	IngressCounter uint64
	RateLimit      uint64
	SynLog         uint64 // TCP pipe-open log rule (tagSynLog)
	FinLog         uint64 // TCP pipe-close log rule (tagFinLog)
	FirstAccept    uint64 // earliest accept-all/port-accept rule for this IP
	FirstWhitelist uint64 // earliest non-auto whitelist rule for this IP
}

// Handles is LoadHandles's full result: every handle Manager's incremental
// mutation path needs, either to delete a rule outright or to anchor a new
// rule's insertion position.
type Handles struct {
	Catchall     uint64
	ByAssignment map[int32]AssignmentHandles
	ByIP         map[string]IPHandles
	ByACLEntry   map[int32][]uint64 // 1 handle (host-wide) or 2 (tcp+udp port-scoped)
}

func assignmentHandles(h *Handles, id int32) *AssignmentHandles {
	a := h.ByAssignment[id]
	return &a
}

func ipHandles(h *Handles, ip string) *IPHandles {
	i := h.ByIP[ip]
	return &i
}

// LoadHandles reads the live ruleset (same `nft -j list table` calls
// LoadState already makes) and additionally surfaces every rule handle the
// incremental mutation path needs — the DNAT/ACL comments already carry
// enough to identify their owner; SNAT/egress/rate-limit/accept rules carry
// the tagged comments added alongside this (see comment.go), and the fixed
// catchallComment marks the always-last "ip daddr @managed_ips drop" rule.
// Manager's mutation path uses this instead of the older
// FindAssignmentHandle (still kept as-is for billing's best-effort
// RuleMapping, unrelated to this change) — these handles are load-bearing
// now, not just informational.
func LoadHandles() (Handles, error) {
	natRules, err := listTableJSON(NatTable)
	if err != nil {
		return Handles{}, err
	}
	filterRules, err := listTableJSON(FilterTable)
	if err != nil {
		return Handles{}, err
	}

	h := Handles{
		ByAssignment: map[int32]AssignmentHandles{},
		ByIP:         map[string]IPHandles{},
		ByACLEntry:   map[int32][]uint64{},
	}

	for _, r := range natRules {
		if r.Comment == "" {
			continue
		}
		switch r.Chain {
		case "prerouting":
			if id, _, _, _, _, ok := decodeAssignmentComment(r.Comment); ok {
				a := assignmentHandles(&h, id)
				a.DNAT = uint64(r.Handle)
				h.ByAssignment[id] = *a
			}
		case "postrouting":
			if id, ok := decodeTaggedComment(tagSNAT, r.Comment); ok {
				a := assignmentHandles(&h, id)
				a.SNAT = uint64(r.Handle)
				h.ByAssignment[id] = *a
			}
		}
	}

	for _, r := range filterRules {
		if r.Comment == "" {
			continue
		}
		switch r.Chain {
		case "inbound":
			if r.Comment == catchallComment {
				h.Catchall = uint64(r.Handle)
				continue
			}
			if ip := parseCounterComment(r.Comment); ip != "" {
				i := ipHandles(&h, ip)
				i.IngressCounter = uint64(r.Handle)
				h.ByIP[ip] = *i
				continue
			}
			if ip, ok := decodeIPTaggedComment(tagRateLimit, r.Comment); ok {
				i := ipHandles(&h, ip)
				i.RateLimit = uint64(r.Handle)
				h.ByIP[ip] = *i
				continue
			}
			if ip, ok := decodeIPTaggedComment(tagSynLog, r.Comment); ok {
				i := ipHandles(&h, ip)
				i.SynLog = uint64(r.Handle)
				h.ByIP[ip] = *i
				continue
			}
			if ip, ok := decodeIPTaggedComment(tagFinLog, r.Comment); ok {
				i := ipHandles(&h, ip)
				i.FinLog = uint64(r.Handle)
				h.ByIP[ip] = *i
				continue
			}
			if id, ok := decodeTaggedComment(tagAccept, r.Comment); ok {
				a := assignmentHandles(&h, id)
				a.Accept = uint64(r.Handle)
				h.ByAssignment[id] = *a
				if ip, ok := ruleDaddr(r); ok {
					i := ipHandles(&h, ip)
					if i.FirstAccept == 0 {
						i.FirstAccept = uint64(r.Handle)
					}
					h.ByIP[ip] = *i
				}
				continue
			}
			if id, _, action, autoCreated, ok := decodeACLComment(r.Comment); ok {
				h.ByACLEntry[id] = append(h.ByACLEntry[id], uint64(r.Handle))
				if action == model.ACLWhitelist && !autoCreated {
					if ip, ok := ruleDaddr(r); ok {
						i := ipHandles(&h, ip)
						if i.FirstWhitelist == 0 {
							i.FirstWhitelist = uint64(r.Handle)
						}
						h.ByIP[ip] = *i
					}
				}
				continue
			}
		case "outbound":
			if id, ok := decodeTaggedComment(tagEgress, r.Comment); ok {
				a := assignmentHandles(&h, id)
				a.Egress = uint64(r.Handle)
				h.ByAssignment[id] = *a
			}
		}
	}

	return h, nil
}

// ruleDaddr extracts the "ip daddr <ip>" match value from a rule's
// expressions, same as LoadState's own ACL-parsing loop.
func ruleDaddr(r jRule) (string, bool) {
	for _, e := range r.Expr {
		if protocol, field, right, ok := matchField(e); ok && protocol == "ip" && field == "daddr" {
			if s, ok := asString(right); ok {
				return s, true
			}
		}
	}
	return "", false
}
