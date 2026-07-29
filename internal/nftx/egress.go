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
