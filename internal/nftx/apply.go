package nftx

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"time"
)

// Apply feeds an nft(8) script to `nft -f -` (read from stdin), which loads
// it as a single atomic transaction: either the whole script applies, or
// none of it does. Requires CAP_NET_ADMIN (root).
func Apply(script string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "nft", "-f", "-")
	cmd.Stdin = bytes.NewBufferString(script)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("nft -f -: %w: %s", err, stderr.String())
	}
	return nil
}

// ListRuleset returns `nft list ruleset` output, for debugging/verification.
func ListRuleset() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "nft", "list", "ruleset")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("nft list ruleset: %w: %s", err, stderr.String())
	}
	return stdout.String(), nil
}

// DeleteTables removes both nftool tables entirely (used for a clean
// teardown / test reset). Ignores "no such file" errors so it's safe to
// call when the tables don't exist yet.
func DeleteTables() error {
	script := "delete table ip " + NatTable + "\n" + "delete table ip " + FilterTable + "\n"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "nft", "-f", "-")
	cmd.Stdin = bytes.NewBufferString(script)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run() // best-effort; tables may not exist
	return nil
}
