package nftx

import "strings"

// IPCounter holds packet/byte counts for one public IP.
type IPCounter struct {
	Packets uint64
	Bytes   uint64
}

// LoadCounters reads per-IP counter values from the live filter table.
// It looks for rules with comments in the format "cnt;ip=<publicIP>" and
// extracts the counter expression values. Returns a map keyed by public IP.
func LoadCounters() (map[string]IPCounter, error) {
	rules, err := listTableJSON(FilterTable)
	if err != nil {
		return nil, err
	}

	counters := make(map[string]IPCounter)
	for _, r := range rules {
		if r.Chain != "inbound" || r.Comment == "" {
			continue
		}
		ip := parseCounterComment(r.Comment)
		if ip == "" {
			continue
		}
		for _, e := range r.Expr {
			counter, ok := e["counter"].(map[string]any)
			if !ok {
				continue
			}
			pkts := asUint64(counter["packets"])
			byts := asUint64(counter["bytes"])
			counters[ip] = IPCounter{Packets: pkts, Bytes: byts}
			break
		}
	}
	return counters, nil
}

// parseCounterComment extracts the IP from a counter rule comment.
// Format: "cnt;ip=1.2.3.4"
func parseCounterComment(c string) string {
	if !strings.HasPrefix(c, "cnt;") {
		return ""
	}
	parts := strings.Split(c, ";")
	for _, p := range parts {
		if v, ok := strings.CutPrefix(p, "ip="); ok {
			return v
		}
	}
	return ""
}

func asUint64(v any) uint64 {
	switch n := v.(type) {
	case float64:
		return uint64(n)
	default:
		return 0
	}
}
