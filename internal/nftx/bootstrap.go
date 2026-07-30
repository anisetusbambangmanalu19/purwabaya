package nftx

import "fmt"

// Bootstrap creates the tables/chains/set skeleton and the one-time
// catchall drop rule if they don't exist yet. Idempotent — safe to call
// on every `serve` startup and defensively before every CLI one-shot
// mutating command: the skeleton statements below are themselves
// idempotent (nft's `add table`/`add chain`/`add set` are create-if-
// missing), but the catchall rule itself must never be added twice (it'd
// leave two catchalls, and anything added after the first one would
// never be reachable), so this checks for its existing handle first via
// LoadHandles and no-ops if the ruleset is already set up.
func Bootstrap() error {
	h, err := LoadHandles()
	if err != nil {
		return fmt.Errorf("nftx: bootstrap: check existing state: %w", err)
	}
	if h.Catchall != 0 {
		return nil // already bootstrapped
	}

	script := fmt.Sprintf(
		"add table ip %s\n"+
			"add table ip %s\n"+
			"add chain ip %s prerouting { type nat hook prerouting priority -100; }\n"+
			"add chain ip %s postrouting { type nat hook postrouting priority 100; }\n"+
			"add set ip %s %s { type ipv4_addr; }\n"+
			"add chain ip %s inbound { type filter hook prerouting priority -110; }\n"+
			"add chain ip %s outbound { type filter hook postrouting priority 50; }\n"+
			"add rule ip %s inbound %s\n",
		NatTable, FilterTable,
		NatTable, NatTable,
		FilterTable, ManagedSet,
		FilterTable, FilterTable,
		FilterTable, catchallRuleText(),
	)
	if err := Apply(script); err != nil {
		return fmt.Errorf("nftx: bootstrap: %w", err)
	}
	return nil
}
