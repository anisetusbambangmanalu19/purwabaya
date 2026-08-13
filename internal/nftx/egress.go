package nftx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// jCounterItem decodes one {"counter": {...}} element from `nft -j list
// table` output — a sibling of jItem's {"rule": {...}} shape, for named
// counter objects rather than rules.
type jCounterItem struct {
	Counter *jCounterObj `json:"counter"`
}

type jCounterObj struct {
	Name    string `json:"name"`
	Packets uint64 `json:"packets"`
	Bytes   uint64 `json:"bytes"`
}

type jCounterTop struct {
	Nftables []jCounterItem `json:"nftables"`
}

// LoadEgressCounters reads the named per-assignment egress counter
// objects (see EgressCounterPrefix in render.go) from the live filter
// table and returns their current packet/byte totals keyed by assignment
// ID. Unlike LoadCounters (an anonymous counter embedded in a rule, reset
// whenever Render flushes the chain), these are named counter objects
// that survive a full re-render — see egressCounterRule.
func LoadEgressCounters() (map[int32]IPCounter, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "nft", "-j", "list", "table", "ip", FilterTable)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if strings.Contains(stderr.String(), "No such file or directory") {
			return nil, nil
		}
		return nil, fmt.Errorf("nft -j list table ip %s: %w: %s", FilterTable, err, stderr.String())
	}

	var top jCounterTop
	if err := json.Unmarshal(stdout.Bytes(), &top); err != nil {
		return nil, fmt.Errorf("parse nft -j output for table %s: %w", FilterTable, err)
	}

	out := make(map[int32]IPCounter)
	for _, item := range top.Nftables {
		if item.Counter == nil {
			continue
		}
		idStr, ok := strings.CutPrefix(item.Counter.Name, EgressCounterPrefix)
		if !ok {
			continue
		}
		id, err := strconv.ParseInt(idStr, 10, 32)
		if err != nil {
			continue
		}
		out[int32(id)] = IPCounter{Packets: item.Counter.Packets, Bytes: item.Counter.Bytes}
	}
	return out, nil
}

// ResetEgressCounter zeroes one assignment's named egress counter via
// `nft reset counter` — an atomic kernel-side read-and-reset, so no
// traffic counted right up to the reset is lost or double-counted the
// way a separate list-then-zero would risk. The pre-reset value nft
// prints is discarded here; callers that need it should read it via
// LoadEgressCounters first (e.g. to checkpoint it) before resetting.
//
// Currently unused by the active checkpoint flow — Counter.Checkpoint
// calls ResetAllCounters instead (one command for every assignment at
// once, at explicit request, accepting that it also resets the
// unrelated per-IP ingress counter internal/counter uses — see
// ResetAllCounters). Left here as a still-working, more surgical
// alternative if per-assignment reset is wanted again later.
func ResetEgressCounter(assignmentID int32) error {
	name := fmt.Sprintf("%s%d", EgressCounterPrefix, assignmentID)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "nft", "reset", "counter", "ip", FilterTable, name)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("nft reset counter ip %s %s: %w: %s", FilterTable, name, err, stderr.String())
	}
	return nil
}

// ResetAllCounters zeroes every named counter object in the filter table
// in one `nft reset counters table` command — faster than one `nft reset
// counter` invocation per assignment for a table with many assignments,
// at a deliberate, explicitly-accepted cost: it also resets any other
// counter sharing that table, including
// the unrelated per-IP ingress counter internal/counter reads for its
// own JSONL output. That was flagged as a real behavior change (ingress
// byte counts will start periodically dropping back to zero in sync with
// billing checkpoints, not stay a continuously-growing lifetime total)
// and accepted anyway — don't revert to the scoped per-assignment reset
// without being asked.
func ResetAllCounters() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "nft", "reset", "counters", "table", "ip", FilterTable)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("nft reset counters table ip %s: %w: %s", FilterTable, err, stderr.String())
	}
	return nil
}
