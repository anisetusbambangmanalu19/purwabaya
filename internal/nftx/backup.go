package nftx

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// DefaultBackupDir is where Backup writes snapshots when the caller
// hasn't configured a different directory.
const DefaultBackupDir = "/var/backups/purwabaya"

// Backup snapshots the current live state of both purwabaya tables — the
// verbatim `nft list table` output, not our own re-render — to a
// timestamped file under dir, and returns its path. This is meant to run
// immediately before every real Apply, so a bad change can be rolled back
// with `nft -f <backup>`. If neither table exists yet (fresh install,
// nothing applied so far), it still writes an (empty) marker file rather
// than erroring, so callers can rely on Backup always succeeding when dir
// is writable.
func Backup(dir string) (path string, err error) {
	if dir == "" {
		dir = DefaultBackupDir
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", fmt.Errorf("create backup dir %s: %w", dir, err)
	}

	var buf bytes.Buffer
	for _, table := range []string{NatTable, FilterTable} {
		out, err := listTableRaw(table)
		if err != nil {
			return "", fmt.Errorf("snapshot table %s: %w", table, err)
		}
		buf.WriteString(out)
		buf.WriteString("\n")
	}

	name := fmt.Sprintf("purwabaya-backup-%s.conf", time.Now().UTC().Format("20060102T150405.000000000Z"))
	path = filepath.Join(dir, name)
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		return "", fmt.Errorf("write backup %s: %w", path, err)
	}
	return path, nil
}
