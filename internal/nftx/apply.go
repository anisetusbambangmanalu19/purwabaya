package nftx

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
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

// diffScripts returns a unified diff (`diff -u`) between two script texts.
// diff's exit status 1 just means "differences found" — not an error;
// only status >1 (bad invocation) is treated as a real error.
func diffScripts(before, after string) (string, error) {
	beforeFile, err := os.CreateTemp("", "purwabaya-diff-before-*.conf")
	if err != nil {
		return "", fmt.Errorf("create diff temp file: %w", err)
	}
	defer os.Remove(beforeFile.Name())
	defer beforeFile.Close()

	afterFile, err := os.CreateTemp("", "purwabaya-diff-after-*.conf")
	if err != nil {
		return "", fmt.Errorf("create diff temp file: %w", err)
	}
	defer os.Remove(afterFile.Name())
	defer afterFile.Close()

	if _, err := beforeFile.WriteString(before); err != nil {
		return "", fmt.Errorf("write diff temp file: %w", err)
	}
	if _, err := afterFile.WriteString(after); err != nil {
		return "", fmt.Errorf("write diff temp file: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "diff", "-u", "--label=current-live-ruleset", "--label=would-be-ruleset", beforeFile.Name(), afterFile.Name())
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
		return stdout.String(), nil // differences found — expected, not an error
	}
	if err != nil {
		return "", fmt.Errorf("diff -u: %w: %s", err, stderr.String())
	}
	return stdout.String(), nil // identical, empty diff
}

// commentBlock prefixes every line of s with "# " so it's inert as an
// nft(8) script comment (nft comments run to end-of-line, so arbitrary
// diff content is always safe here).
func commentBlock(title, s string) string {
	var b strings.Builder
	b.WriteString("# --- " + title + " ---\n")
	if strings.TrimSpace(s) == "" {
		b.WriteString("# (no changes)\n")
	} else {
		for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
			b.WriteString("# " + line + "\n")
		}
	}
	b.WriteString("# --- end diff ---\n\n")
	return b.String()
}

// WriteDryRun writes a rendered script to a temporary .conf file for
// manual review instead of applying it, and validates it with `nft -c -f`
// (check mode — never touches the live ruleset) so a syntax problem
// surfaces immediately rather than silently at the next real Apply. The
// file opens with a unified diff (as `#` comments) against the *current*
// live ruleset, so the operator sees exactly what would change before
// deciding to re-run the same command without --dry-run. The file is
// always written and its path always returned, even when the syntax check
// or diff computation fails, so the operator has something to open.
func WriteDryRun(script string) (path string, err error) {
	var header string
	if current, loadErr := LoadState(); loadErr == nil {
		if currentScript, renderErr := Render(current); renderErr == nil {
			if diff, diffErr := diffScripts(currentScript, script); diffErr == nil {
				header = commentBlock("diff vs current live ruleset", diff)
			}
		}
	}
	// A failure computing the diff (LoadState/Render/diffScripts) is not
	// fatal to the dry-run itself — the operator still gets the full
	// would-be script, just without the comparison header.

	f, err := os.CreateTemp("", "purwabaya-dryrun-*.conf")
	if err != nil {
		return "", fmt.Errorf("create dry-run file: %w", err)
	}
	defer f.Close()

	if _, err := f.WriteString(header + script); err != nil {
		return f.Name(), fmt.Errorf("write dry-run file: %w", err)
	}
	path = f.Name()

	if err := CheckSyntax(path); err != nil {
		return path, fmt.Errorf("dry-run script written to %s but failed syntax check: %w", path, err)
	}
	return path, nil
}

// listTableRaw returns `nft list table ip <name>` verbatim, or "" if the
// table doesn't exist yet. Used by Backup to snapshot exactly what's live
// (not our own re-render) before a real Apply.
func listTableRaw(table string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "nft", "list", "table", "ip", table)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if strings.Contains(stderr.String(), "No such file or directory") {
			return "", nil
		}
		return "", fmt.Errorf("nft list table ip %s: %w: %s", table, err, stderr.String())
	}
	return stdout.String(), nil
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

// DeleteTables removes both purwabaya tables entirely (used for a clean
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
