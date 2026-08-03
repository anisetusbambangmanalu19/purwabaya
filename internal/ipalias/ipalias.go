// Package ipalias shells out to the `ip`(8) binary (iproute2) to attach or
// remove a public IP as a /32 alias on a local interface, and to detect
// which interface the host would use to reach the public internet. This is
// the same "never link netlink directly, always shell out to a CLI tool"
// approach internal/nftx takes with `nft` — nftx remains the only package
// that talks to `nft`, this package is `ip`'s equivalent.
package ipalias

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// DefaultProbeIP is a fixed, globally-routable address used only to ask the
// kernel's routing table which interface/route it would pick — no packet is
// actually sent to it (see DetectWANIface).
const DefaultProbeIP = "1.1.1.1"

// AddAlias runs `ip addr add <ip>/32 dev <iface>`. If ip is already
// configured on iface (RTNETLINK "File exists" — e.g. a prior purwabaya
// run already added it, or an operator did), that's treated as success
// rather than an error, mirroring nftx.Bootstrap's create-if-absent
// idempotency: assigning the same public IP twice must never fail here.
func AddAlias(iface, ip string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ip", "addr", "add", ip+"/32", "dev", iface)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if strings.Contains(stderr.String(), "File exists") {
			return nil
		}
		return fmt.Errorf("ip addr add %s/32 dev %s: %w: %s", ip, iface, err, stderr.String())
	}
	return nil
}

// DelAlias runs `ip addr del <ip>/32 dev <iface>`. If ip is already absent
// from iface (RTNETLINK "Cannot assign requested address"), that's treated
// as success rather than an error, mirroring nftx.DeleteTables'
// best-effort teardown tolerance.
func DelAlias(iface, ip string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ip", "addr", "del", ip+"/32", "dev", iface)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if strings.Contains(stderr.String(), "Cannot assign requested address") {
			return nil
		}
		return fmt.Errorf("ip addr del %s/32 dev %s: %w: %s", ip, iface, err, stderr.String())
	}
	return nil
}

// DetectWANIface asks the kernel which interface it would use to reach
// probe, via `ip route get <probe>` — a pure routing-table lookup, no
// packet is sent. Used to resolve --wan-iface=auto into a device name
// without the operator having to already know it.
func DetectWANIface(probe string) (iface string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ip", "route", "get", probe)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ip route get %s: %w: %s", probe, err, stderr.String())
	}

	fields := strings.Fields(stdout.String())
	for i, f := range fields {
		if f == "dev" && i+1 < len(fields) {
			return fields[i+1], nil
		}
	}
	return "", fmt.Errorf("ip route get %s: no \"dev\" field in output: %q", probe, stdout.String())
}
