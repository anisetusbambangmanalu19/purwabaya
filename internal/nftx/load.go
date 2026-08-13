package nftx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"equnix.asia/purwabaya/internal/model"
)

// jItem is one element of the top-level "nftables" array in `nft -j`
// output: exactly one of these keys is set per element.
type jItem struct {
	Rule *jRule `json:"rule"`
}

type jRule struct {
	Chain   string           `json:"chain"`
	Handle  int              `json:"handle"`
	Comment string           `json:"comment"`
	Expr    []map[string]any `json:"expr"`
}

type jTop struct {
	Nftables []jItem `json:"nftables"`
}

// listTableJSON returns the parsed rules of one table, or nil if the
// table doesn't exist yet (fresh install / after a full cascade). Any
// other nft failure is a real error.
func listTableJSON(table string) ([]jRule, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "nft", "-j", "list", "table", "ip", table)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if strings.Contains(stderr.String(), "No such file or directory") {
			return nil, nil
		}
		return nil, fmt.Errorf("nft -j list table ip %s: %w: %s", table, err, stderr.String())
	}

	var top jTop
	if err := json.Unmarshal(stdout.Bytes(), &top); err != nil {
		return nil, fmt.Errorf("parse nft -j output for table %s: %w", table, err)
	}
	var rules []jRule
	for _, item := range top.Nftables {
		if item.Rule != nil {
			rules = append(rules, *item.Rule)
		}
	}
	return rules, nil
}

// exprField reads expr[i]["match"]["left"]["payload"]["field"|"protocol"]
// shaped values out of the loosely-typed expr map produced by encoding/json
// (map[string]any / []any everywhere).
func matchField(expr map[string]any) (protocol, field string, right any, ok bool) {
	m, ok := expr["match"].(map[string]any)
	if !ok {
		return "", "", nil, false
	}
	left, ok := m["left"].(map[string]any)
	if !ok {
		return "", "", nil, false
	}
	payload, ok := left["payload"].(map[string]any)
	if !ok {
		return "", "", nil, false
	}
	protocol, _ = payload["protocol"].(string)
	field, _ = payload["field"].(string)
	return protocol, field, m["right"], true
}

func asString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

func asInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case string:
		return 0, false
	default:
		return 0, false
	}
}

// LoadState reconstructs the full desired-state model by reading back the
// live kernel ruleset: it is the only "database" purwabaya has.
func LoadState() (State, error) {
	natRules, err := listTableJSON(NatTable)
	if err != nil {
		return State{}, err
	}
	filterRules, err := listTableJSON(FilterTable)
	if err != nil {
		return State{}, err
	}

	var st State

	// Assignments: read only the prerouting (DNAT) rules; the mirrored
	// SNAT rule in postrouting carries no comment and is never a source.
	for _, r := range natRules {
		if r.Chain != "prerouting" || r.Comment == "" {
			continue
		}
		id, ts, typ, proto, userID, ok := decodeAssignmentComment(r.Comment)
		if !ok {
			continue
		}
		a := model.Assignment{ID: id, Type: typ, Proto: proto, UserID: userID, CreatedAt: ts}
		for _, e := range r.Expr {
			if protocol, field, right, ok := matchField(e); ok {
				switch {
				case protocol == "ip" && field == "daddr":
					if s, ok := asString(right); ok {
						a.PublicIP = s
					}
				case (protocol == "tcp" || protocol == "udp") && field == "dport":
					if n, ok := asInt(right); ok {
						a.PublicPort = n
					}
				}
			}
			if dnat, ok := e["dnat"].(map[string]any); ok {
				if s, ok := asString(dnat["addr"]); ok {
					a.LocalIP = s
				}
				if n, ok := asInt(dnat["port"]); ok {
					a.LocalPort = n
				}
			}
		}
		st.Assignments = append(st.Assignments, a)
	}

	// Filter chain: rate-limit rules (uncommented, identified by the
	// "limit" expr) become IPSettings; commented rules become ACLEntry
	// (deduped by ID, since a port-scoped entry renders as two rules:
	// tcp+udp). Every other rule (accept-all, final drop) is a pure
	// derived rule regenerated fresh from Assignments and carries no
	// information worth reading back.
	settingsByIP := map[string]model.IPSettings{}
	aclByID := map[int32]model.ACLEntry{}

	for _, r := range filterRules {
		if r.Chain != "inbound" {
			continue
		}

		var ip, sourceIP string
		var port int
		hasLimit, hasLog := false, false
		var rate, burst int
		var logPrefix string

		for _, e := range r.Expr {
			protocol, field, right, ok := matchField(e)
			if ok {
				switch {
				case protocol == "ip" && field == "daddr":
					if s, ok := asString(right); ok && !strings.HasPrefix(s, "@") {
						ip = s
					}
				case protocol == "ip" && field == "saddr":
					if s, ok := asString(right); ok {
						sourceIP = s
					}
				case (protocol == "tcp" || protocol == "udp") && field == "dport":
					if n, ok := asInt(right); ok {
						port = n
					}
				}
			}
			if limit, ok := e["limit"].(map[string]any); ok {
				hasLimit = true
				if n, ok := asInt(limit["rate"]); ok {
					rate = n
				}
				if n, ok := asInt(limit["burst"]); ok {
					burst = n
				}
			}
			if logExpr, ok := e["log"].(map[string]any); ok {
				hasLog = true
				logPrefix, _ = logExpr["prefix"].(string)
			}
		}
		_ = logPrefix

		if ip == "" {
			continue // the final `ip daddr @managed_ips drop` catch-all, or unrecognized
		}

		if hasLimit && r.Comment == "" {
			s := settingsByIP[ip]
			s.PublicIP = ip
			s.RateLimitPPS = rate
			s.RateBurst = burst
			if hasLog {
				s.LoggingOn = true
			}
			settingsByIP[ip] = s
			continue
		}

		if r.Comment == "" {
			continue // derived accept-all rule, nothing to read back
		}

		id, ts, action, autoCreated, ok := decodeACLComment(r.Comment)
		if !ok {
			continue
		}
		aclByID[id] = model.ACLEntry{
			ID:          id,
			PublicIP:    ip,
			SourceIP:    sourceIP,
			Port:        port,
			Action:      action,
			AutoCreated: autoCreated,
			CreatedAt:   ts,
		}
	}

	// A logging-enabled IP with no explicit rate limit still needs its
	// LoggingOn flag recovered from a blacklist rule's log expr, since
	// there may be no rate-limit rule to carry it. Second pass over the
	// same filter rules picks that up.
	for _, r := range filterRules {
		if r.Chain != "inbound" || r.Comment == "" {
			continue
		}
		var ip string
		hasLog := false
		for _, e := range r.Expr {
			if protocol, field, right, ok := matchField(e); ok && protocol == "ip" && field == "daddr" {
				if s, ok := asString(right); ok {
					ip = s
				}
			}
			if _, ok := e["log"].(map[string]any); ok {
				hasLog = true
			}
		}
		if ip != "" && hasLog {
			s := settingsByIP[ip]
			s.PublicIP = ip
			s.LoggingOn = true
			settingsByIP[ip] = s
		}
	}

	for _, s := range settingsByIP {
		st.Settings = append(st.Settings, s)
	}
	for _, e := range aclByID {
		st.ACL = append(st.ACL, e)
	}

	return st, nil
}

// FindAssignmentHandle re-reads the live prerouting chain and returns the
// current nft rule handle for the DNAT rule belonging to assignment id.
// Since mutations are incremental now (see incremental.go), an unrelated
// rule's handle is typically stable across a later Apply — only a rule
// that's itself deleted/re-added gets a new one — but that hasn't been
// hardened into a guarantee anywhere in this codebase, so callers should
// still treat the returned handle as informational rather than something
// to rely on for later lookups.
func FindAssignmentHandle(id int32) (handle uint64, ok bool, err error) {
	rules, err := listTableJSON(NatTable)
	if err != nil {
		return 0, false, err
	}
	for _, r := range rules {
		if r.Chain != "prerouting" || r.Comment == "" {
			continue
		}
		rid, _, _, _, _, ok := decodeAssignmentComment(r.Comment)
		if ok && rid == id {
			return uint64(r.Handle), true, nil
		}
	}
	return 0, false, nil
}
