package billing

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"equnix.asia/purwabaya/internal/nftx"
)

// DefaultCheckpointPath is the default billing checkpoint file location
// (dev plan §3.3).
const DefaultCheckpointPath = "/mnt/nvme/billing/checkpoint.gob"

// DefaultCheckpointInterval is the default checkpoint interval. A
// checkpoint tick is also when each assignment's egress counter gets
// flushed (unconditionally — see Counter.Checkpoint) — this is the
// period length billing operates on, not just a background-loop cadence.
const DefaultCheckpointInterval = time.Minute

// CheckpointEntry is one point-in-time dump of the whole ledger, as
// appended to the checkpoint log every --checkpoint-interval tick.
// Timestamp is when this snapshot was taken. Which purwabaya instance
// took it isn't carried here — PushConn.Push sends that separately, as a
// raw 4-byte NodeID prefix on every TCP push, so it isn't repeated inside
// the gob payload too. Timestamp doesn't live on EgressRecord itself —
// every record in the same entry shares the same snapshot time, so
// stating it per-record would just repeat the same value across the
// whole slice.
type CheckpointEntry struct {
	Timestamp int64
	Records   []EgressRecord
}

// CheckpointLog is a sink for CheckpointEntry snapshots, doubling as a
// local delivery outbox for the TCP push to Caraka Cloud (see
// Counter.Checkpoint): every tick's Append adds a new entry rather than
// replacing the last one, so entries accumulate here until a push
// actually succeeds, at which point Clear empties the file back out. An
// HTTP push used to also use this same ReadBytes/Clear pattern
// (internal/billing/push.go, PushCheckpoint) — that file has since been
// deleted outright at explicit request, not just pulled out of the
// active checkpoint flow; don't reintroduce an HTTP push path without
// being asked. Not safe for concurrent Append/Clear/ReadBytes calls from multiple
// goroutines — the checkpoint ticker loop (and, via the on-demand
// /billing/checkpoint endpoint, one HTTP request at a time) is the only
// intended caller.
//
// On-disk format: a sequence of independently-decodable frames, each a
// 4-byte big-endian length prefix followed by that many bytes of a
// *self-contained* gob encoding of one CheckpointEntry (its own gob type
// info included, not shared with any other frame) — see Append and
// readCheckpointEntry. This isn't for TCP framing (PushConn.Push still
// just writes whatever ReadBytes returns as-is, no extra wrapping on
// top) — it's because OpenCheckpointLog is called fresh on every
// serve restart, appending a brand new gob.Encoder's output onto bytes an
// *earlier* encoder instance already wrote. A single long-lived
// gob.Encoder writing one continuous stream (the previous design) breaks
// under that: gob type IDs are scoped per Encoder instance, so a lone
// gob.Decoder reading straight through re-encounters what looks like a
// duplicate type definition once it crosses from one encoder's output
// into the next and fails with "gob: duplicate type received". Framing
// each entry with its own length prefix and its own from-scratch
// Encoder/Decoder makes every entry decodable on its own, independent of
// how many separate process lifetimes wrote to the file.
type CheckpointLog struct {
	path string
	f    *os.File
}

// OpenCheckpointLog opens (creating it, and its parent directory if
// missing, if needed) an append-only file at path.
func OpenCheckpointLog(path string) (*CheckpointLog, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("checkpoint: create directory for %s: %w", path, err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return nil, fmt.Errorf("checkpoint: open %s: %w", path, err)
	}
	return &CheckpointLog{path: path, f: f}, nil
}

// Append gob-encodes entry into its own self-contained buffer (a fresh
// gob.Encoder, carrying its own type info — see CheckpointLog's doc
// comment for why) and writes it to the log as a 4-byte big-endian
// length prefix followed by that many bytes of the encoding.
func (l *CheckpointLog) Append(entry CheckpointEntry) error {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(entry); err != nil {
		return fmt.Errorf("checkpoint: append: encode: %w", err)
	}
	var lenPrefix [4]byte
	binary.BigEndian.PutUint32(lenPrefix[:], uint32(buf.Len()))
	if _, err := l.f.Write(lenPrefix[:]); err != nil {
		return fmt.Errorf("checkpoint: append: write length prefix: %w", err)
	}
	if _, err := l.f.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("checkpoint: append: write entry: %w", err)
	}
	return nil
}

// ReadBytes returns the raw gob-encoded bytes currently sitting in the
// log file, exactly as stored on disk — everything still pending
// delivery to Caraka Cloud, unparsed (including whatever Append just
// wrote, since a plain os.File write is immediately visible to a
// separate read of the same underlying file, no extra flush needed).
// This is what PushConn.Push sends as-is (see its doc comment), so the
// wire payload is identical to the file's own on-disk encoding — no
// encryption/JSON transform/re-encode step in between. A missing file
// reads as an empty (nil) payload, not an error.
func (l *CheckpointLog) ReadBytes() ([]byte, error) {
	b, err := os.ReadFile(l.path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("checkpoint: read %s: %w", l.path, err)
	}
	return b, nil
}

// Clear truncates the log back to empty and starts a fresh gob stream —
// called once a push has successfully delivered everything that was in
// the file, so the next Append starts a clean outbox instead of
// re-sending already-delivered entries on every future tick.
//
// Always attempts the reopen even if closing the old handle failed, so
// l.f ends up pointed at a working file whenever the reopen itself
// succeeds — leaving l.f on a stale/closed handle after a failed Close
// would otherwise permanently break every future Append.
func (l *CheckpointLog) Clear() error {
	closeErr := l.f.Close()
	f, err := os.OpenFile(l.path, os.O_TRUNC|os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("checkpoint: truncate %s: %w", l.path, err)
	}
	l.f = f
	if closeErr != nil {
		return fmt.Errorf("checkpoint: close %s before clear: %w", l.path, closeErr)
	}
	return nil
}

// Close closes the underlying file.
func (l *CheckpointLog) Close() error {
	return l.f.Close()
}

// DecodeCheckpointEntries reads every CheckpointEntry in the checkpoint
// file at path, oldest first — see CheckpointLog's doc comment for the
// on-disk framing this reads (length-prefixed, independently-decodable
// frames, not one continuous gob stream). A missing file is treated as
// empty (fresh start), not an error. Used by Restore (to find the last
// entry) — needs the decoded entries rather than the raw bytes
// CheckpointLog.ReadBytes returns for pushing.
func DecodeCheckpointEntries(path string) ([]CheckpointEntry, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()

	var entries []CheckpointEntry
	for {
		entry, err := readCheckpointEntry(f)
		if err != nil {
			if err == io.EOF {
				break
			}
			return nil, fmt.Errorf("decode %s: %w", path, err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// readCheckpointEntry reads one length-prefixed, self-contained gob frame
// from r (see CheckpointLog.Append) and decodes it into a CheckpointEntry
// with a fresh gob.Decoder — each frame carries its own gob type info, so
// this doesn't depend on any state from a previous frame. Returns io.EOF
// (unwrapped, so callers can loop on it like bufio/gob conventions do) if
// r is exhausted right at a frame boundary; any other read/decode failure
// mid-frame is wrapped.
func readCheckpointEntry(r io.Reader) (CheckpointEntry, error) {
	var lenPrefix [4]byte
	if _, err := io.ReadFull(r, lenPrefix[:]); err != nil {
		if err == io.EOF {
			return CheckpointEntry{}, io.EOF
		}
		return CheckpointEntry{}, fmt.Errorf("read length prefix: %w", err)
	}
	n := binary.BigEndian.Uint32(lenPrefix[:])
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return CheckpointEntry{}, fmt.Errorf("read entry body: %w", err)
	}
	var entry CheckpointEntry
	if err := gob.NewDecoder(bytes.NewReader(body)).Decode(&entry); err != nil {
		return CheckpointEntry{}, fmt.Errorf("decode entry: %w", err)
	}
	return entry, nil
}

// Checkpoint polls live nftables egress counters into the ledger
// (CollectEgress — "snapshot", one entry per user with a per-assignment
// ip+port breakdown), flushes every counter in the filter table to zero
// right away (nftx.ResetAllCounters — "flush", unconditional, before the
// entry is even written), appends that snapshot to ckLog ("append"),
// then, if push is non-nil, attempts to deliver everything currently
// pending in ckLog there ("push"):
//
//   - snapshot: CollectEgress reads nftables directly and replaces c's
//     in-memory ledger with one EgressRecord per user — BytesEgress
//     summed across every assignment that user owns, with
//     EgressRecord.Assignments listing which ip+port(s) it came from
//     (Counter.Replace) — this used to run on its own separate
//     --counter-interval ticker (StartEgressCollectLoop); that's gone,
//     collection now only ever happens as the first step of a
//     checkpoint, on --checkpoint-interval alone.
//   - flush: nftx.ResetAllCounters resets every counter in the filter
//     table in one command, not gated on the push below. This is a
//     one-shot table-wide reset, not scoped to just the assignments this
//     tick collected — at explicit request, accepting that it also
//     resets the unrelated per-IP ingress counter internal/counter reads
//     (see ResetAllCounters's doc comment for the full tradeoff). Don't
//     reintroduce a per-assignment reset loop without being asked — that
//     approach (nftx.ResetEgressCounter) has been removed, not just left
//     dangling.
//   - append: the just-collected snapshot goes into ckLog
//   - push: push.Push sends *everything* still in ckLog (this tick's
//     entry plus any earlier ones that failed to deliver — see
//     ReadBytes), not just the entry just appended, over push's
//     persistent TCP connection (reused across ticks — see PushConn)
//   - on success: ckLog.Clear() empties the file — those entries are now
//     Caraka Cloud's problem, no need to keep resending them
//   - on failure (including timeout): the file is left alone, retried
//     bundled with whatever new entry the next checkpoint tick appends
//
// There used to also be a separate HTTP push here, with this exact same
// outbox pattern — pulled out of this function on purpose, not because
// it didn't work, then later deleted outright (internal/billing/push.go)
// at explicit request rather than left dangling. Don't reintroduce an
// HTTP push path without being asked.
func (c *Counter) Checkpoint(ckLog *CheckpointLog, push *PushConn) error {
	// Serializes against a concurrent Checkpoint call from the other
	// caller (background ticker vs. on-demand POST /billing/checkpoint —
	// see checkpointMu's doc comment) — ckLog/push are each unsafe for
	// concurrent use on their own.
	c.checkpointMu.Lock()
	defer c.checkpointMu.Unlock()

	if err := c.CollectEgress(); err != nil {
		return fmt.Errorf("checkpoint: collect egress: %w", err)
	}

	c.mu.RLock()
	snapshot := make([]EgressRecord, 0, len(c.data))
	for _, r := range c.data {
		if r.BytesEgress == 0 {
			continue
		}
		snapshot = append(snapshot, r)
	}
	c.mu.RUnlock()

	if err := nftx.ResetAllCounters(); err != nil {
		log.Printf("checkpoint: reset counters: %v", err)
	}

	if len(snapshot) > 0 {
		entry := CheckpointEntry{Timestamp: time.Now().Unix(), Records: snapshot}
		if err := ckLog.Append(entry); err != nil {
			return err
		}
	}

	if push == nil {
		return nil
	}

	payload, err := ckLog.ReadBytes()
	if err != nil {
		log.Printf("checkpoint: read pending entries from %s, will retry next checkpoint: %v", ckLog.path, err)
		return nil
	}
	if len(payload) == 0 {
		return nil
	}

	respLine, err := push.Push(payload)
	if err != nil {
		log.Printf("checkpoint: tcp push failed, will retry next checkpoint: %v (response so far: %q)", err, respLine)
		return nil
	}
	log.Printf("checkpoint: tcp push succeeded, response: %s", respLine)

	if err := ckLog.Clear(); err != nil {
		log.Printf("checkpoint: clear %s after successful tcp push: %v", ckLog.path, err)
	}
	return nil
}

// StartCheckpointLoop menjalankan Checkpoint secara berkala (dev plan §3.2).
// The returned stop func shuts the loop down cleanly (e.g. on server
// shutdown); callers that don't need to stop it early can ignore it. push
// may be nil (TCP push disabled, see cmdServe's --checkpoint-tcp-addr) —
// this does not close push, that's the caller's responsibility (see
// PushConn.Close), since the same *PushConn is also handed to
// handleBillingCheckpoint for on-demand triggers sharing this one
// persistent connection.
func (c *Counter) StartCheckpointLoop(interval time.Duration, ckLog *CheckpointLog, push *PushConn) (stop func()) {
	return startTickerLoop(interval, func() {
		if err := c.Checkpoint(ckLog, push); err != nil {
			log.Printf("checkpoint error: %v", err)
		}
	})
}

// Restore membaca checkpoint dari path saat startup (dev plan §3.4).
// Reads every entry currently pending in the file (see
// decodeCheckpointEntries) and keeps the last one — the most recent
// snapshot wins; each entry is already a complete point-in-time dump, not
// a delta, so there's nothing to merge across entries. Older entries
// left in the file (e.g. from a push that failed before a restart) are
// deliberately not touched here — they're still owed to Caraka Cloud and
// stay in the file for the next checkpoint's push attempt to pick up. A
// corrupt/unreadable file is returned as an error rather than swallowed —
// callers should treat this as non-fatal (log and continue with an empty
// ledger) since the checkpoint is a safety net, not the source of truth
// (dev plan §3: "bukan mekanisme transaksional").
func (c *Counter) Restore(path string) error {
	entries, err := DecodeCheckpointEntries(path)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if len(entries) == 0 {
		return nil // fresh start, tidak ada checkpoint sebelumnya
	}

	c.mu.Lock()
	c.data = entries[len(entries)-1].Records
	c.mu.Unlock()
	return nil
}
