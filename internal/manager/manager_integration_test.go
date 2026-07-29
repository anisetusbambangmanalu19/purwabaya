package manager

import (
	"os"
	"strings"
	"testing"

	"equnix.asia/purwabaya/internal/nftx"
)

// Integration test against the real kernel nf_tables subsystem. Requires
// root (CAP_NET_ADMIN) to run `nft -f`. Skips itself otherwise.
func requireRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("requires root (CAP_NET_ADMIN) to drive real nftables; run with sudo")
	}
}

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	t.Cleanup(func() {
		nftx.DeleteTables()
	})
	nftx.DeleteTables() // clean slate in case a prior run left tables behind
	m := New()
	m.SetBackupDir(t.TempDir()) // don't litter /var/backups/purwabaya from tests
	return m
}

func rulesetContains(t *testing.T, substr string) bool {
	t.Helper()
	out, err := nftx.ListRuleset()
	if err != nil {
		t.Fatalf("list ruleset: %v", err)
	}
	return strings.Contains(out, substr)
}

func TestHostBlockThenWhitelist(t *testing.T) {
	requireRoot(t)
	m := newTestManager(t)

	id, _, err := m.AssignHostBlock("203.0.113.101", "10.0.0.101", 0, false)
	if err != nil {
		t.Fatalf("AssignHostBlock: %v", err)
	}
	if !rulesetContains(t, "ip daddr 203.0.113.101 dnat to 10.0.0.101") {
		t.Fatal("DNAT rule missing from kernel ruleset")
	}
	if !rulesetContains(t, "203.0.113.101") {
		t.Fatal("managed_ips set missing 203.0.113.101")
	}

	// A blacklist here should be redundant (block mode, no whitelist yet).
	if _, _, err := m.Blacklist("203.0.113.101", "198.51.100.1", 0, false, false); err == nil {
		t.Fatal("expected redundant blacklist to be rejected")
	} else if ae, ok := err.(*AppError); !ok || ae.Code != ErrRedundantACL {
		t.Fatalf("expected ERR_REDUNDANT_ACL, got %v", err)
	}

	wid, _, err := m.Whitelist("203.0.113.101", "198.51.100.5", 0, false, false)
	if err != nil {
		t.Fatalf("Whitelist: %v", err)
	}
	if !rulesetContains(t, "ip daddr 203.0.113.101 ip saddr 198.51.100.5 accept") {
		t.Fatal("whitelist accept rule missing from kernel ruleset")
	}
	_ = wid

	if _, err := m.SetRateLimit("203.0.113.101", 500, 100, false); err != nil {
		t.Fatalf("SetRateLimit: %v", err)
	}
	if !rulesetContains(t, "limit rate over 500/second burst 100 packets") {
		t.Fatal("rate limit rule missing from kernel ruleset")
	}

	if _, err := m.EnableLogging("203.0.113.101", true, false); err != nil {
		t.Fatalf("EnableLogging: %v", err)
	}
	if !rulesetContains(t, "log prefix \"purwabaya:203.0.113.101: \"") {
		t.Fatal("log prefix missing from kernel ruleset")
	}

	cascaded, _, err := m.Deassign(id, false)
	if err != nil {
		t.Fatalf("Deassign: %v", err)
	}
	if !cascaded {
		t.Fatal("expected host-type deassign to cascade")
	}
	if rulesetContains(t, "203.0.113.101") {
		t.Fatal("203.0.113.101 should be fully gone after cascade deassign")
	}
}

func TestPortAssignmentPartialCascade(t *testing.T) {
	requireRoot(t)
	m := newTestManager(t)

	id1, _, err := m.AssignPort("203.0.113.102", 8080, "10.0.0.102", 80, "tcp", 0, false)
	if err != nil {
		t.Fatalf("AssignPort 1: %v", err)
	}
	id2, _, err := m.AssignPort("203.0.113.102", 9090, "10.0.0.102", 90, "tcp", 0, false)
	if err != nil {
		t.Fatalf("AssignPort 2: %v", err)
	}

	if !rulesetContains(t, "tcp dport 8080") || !rulesetContains(t, "tcp dport 9090") {
		t.Fatal("expected both port rules present")
	}

	// Auto-whitelisted port: blacklist scoping it should NOT be redundant.
	if _, _, err := m.Blacklist("203.0.113.102", "198.51.100.9", 8080, false, false); err != nil {
		t.Fatalf("Blacklist on auto-whitelisted port should be allowed: %v", err)
	}

	cascaded, _, err := m.Deassign(id1, false)
	if err != nil {
		t.Fatalf("Deassign id1: %v", err)
	}
	if cascaded {
		t.Fatal("deassigning one port while another remains must not cascade")
	}
	if !rulesetContains(t, "tcp dport 9090") {
		t.Fatal("surviving port 9090 rule should remain")
	}
	if rulesetContains(t, "tcp dport 8080") {
		t.Fatal("deassigned port 8080 rule should be gone")
	}

	cascaded, _, err = m.Deassign(id2, false)
	if err != nil {
		t.Fatalf("Deassign id2: %v", err)
	}
	if !cascaded {
		t.Fatal("deassigning the last port assignment must cascade")
	}
	if rulesetContains(t, "203.0.113.102") {
		t.Fatal("203.0.113.102 should be fully gone after full cascade")
	}
}

func TestPassthruBlacklistNotRedundant(t *testing.T) {
	requireRoot(t)
	m := newTestManager(t)

	if _, _, err := m.AssignHostPassthru("203.0.113.103", "10.0.0.103", 0, false); err != nil {
		t.Fatalf("AssignHostPassthru: %v", err)
	}
	if !rulesetContains(t, "ip daddr 203.0.113.103 accept") {
		t.Fatal("passthru accept-all rule missing")
	}

	if _, _, err := m.Whitelist("203.0.113.103", "198.51.100.1", 0, false, false); err == nil {
		t.Fatal("expected redundant whitelist on passthru to be rejected")
	}

	if _, _, err := m.Blacklist("203.0.113.103", "198.51.100.2", 0, false, false); err != nil {
		t.Fatalf("blacklist on passthru should be allowed: %v", err)
	}
	if !rulesetContains(t, "ip daddr 203.0.113.103 ip saddr 198.51.100.2") {
		t.Fatal("blacklist rule for passthru missing")
	}
}
