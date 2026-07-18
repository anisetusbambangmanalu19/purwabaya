package nftx

import (
	"bytes"
	"context"
	"fmt"
	"os"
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

// CheckSyntax validates an nft(8) script with `nft -c -f` (check mode):
// parses and resolves it against the live ruleset but never applies
// anything. Used by WriteDryRun so a bad dry-run preview is flagged
// immediately rather than only discovered on a later real Apply.
func CheckSyntax(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "nft", "-c", "-f", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("nft -c -f %s: %w: %s", path, err, stderr.String())
	}
	return nil
}

// WriteDryRun writes a rendered script to a temporary .conf file for
// manual review instead of applying it, and validates it with `nft -c -f`
// (check mode — never touches the live ruleset) so a syntax problem
// surfaces immediately rather than silently at the next real Apply. The
// file is always written and its path always returned, even when the
// syntax check fails, so the operator has something to open and fix.
func WriteDryRun(script string) (path string, err error) {
	f, err := os.CreateTemp("", "nftool-dryrun-*.conf")
	if err != nil {
		return "", fmt.Errorf("create dry-run file: %w", err)
	}
	defer f.Close()

	if _, err := f.WriteString(script); err != nil {
		return f.Name(), fmt.Errorf("write dry-run file: %w", err)
	}
	path = f.Name()

	if err := CheckSyntax(path); err != nil {
		return path, fmt.Errorf("dry-run script written to %s but failed syntax check: %w", path, err)
	}
	return path, nil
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
