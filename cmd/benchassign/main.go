// Command benchassign finds out how many public IPs can be assigned to a
// running purwabaya server before per-assign latency starts climbing or a
// request starts failing. It ramps up by calling /api/v1/assign/host-block
// (or /api/v1/assign/port) against a fresh, distinct public IP each time,
// printing latency stats every -report-every assignments so the trend is
// visible while it runs, and stops as soon as a request errors.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type client struct {
	baseURL   string
	sessionID string
	http      *http.Client
}

func (c *client) post(path string, body any) (sequence uint64, err error) {
	b, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequest(http.MethodPost, c.baseURL+path, bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Session-Id", c.sessionID)

	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, fmt.Errorf("decode response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("status %d: %v", resp.StatusCode, out)
	}
	seq, _ := out["sequence"].(float64)
	return uint64(seq), nil
}

func (c *client) deassign(sequence uint64) error {
	_, err := c.post("/api/v1/deassign", map[string]any{"sequence": sequence})
	return err
}

// assignRequestFor builds a deterministic, non-overlapping assign request
// for attempt index i: a fresh public IP per attempt (host-block mode) or a
// fresh public IP+port pair (port mode), so N successive attempts always
// produce N distinct managed IPs, never a conflict on an already-assigned one.
func assignRequestFor(mode, proto, localIP, publicBase string, basePort, i int) (path string, body map[string]any) {
	ip := addToIP(publicBase, i)
	switch mode {
	case "host-block":
		return "/api/v1/assign/host-block", map[string]any{
			"public_ip": ip,
			"local_ip":  localIP,
			"user_id":   int32(1),
		}
	case "port":
		p := basePort + i
		return "/api/v1/assign/port", map[string]any{
			"public_ip":   ip,
			"public_port": p,
			"local_ip":    localIP,
			"local_port":  p,
			"proto":       proto,
			"user_id":     int32(1),
		}
	default:
		return "", nil
	}
}

func addToIP(base string, delta int) string {
	v4 := net.ParseIP(base).To4()
	v := binary.BigEndian.Uint32(v4) + uint32(delta)
	out := make(net.IP, 4)
	binary.BigEndian.PutUint32(out, v)
	return out.String()
}

type result struct {
	i   int
	seq uint64
	dur time.Duration
	err error
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := max(int(math.Ceil(p/100*float64(len(sorted))))-1, 0)
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func printBatch(doneTotal int, batch []time.Duration, elapsed time.Duration) {
	sorted := append([]time.Duration(nil), batch...)
	slices.Sort(sorted)
	var sum time.Duration
	for _, d := range sorted {
		sum += d
	}
	avg := sum / time.Duration(len(sorted))
	fmt.Printf("N=%-7d elapsed=%-10s  min=%-9s avg=%-9s p50=%-9s p95=%-9s max=%-9s\n",
		doneTotal, elapsed.Round(time.Millisecond),
		sorted[0].Round(time.Microsecond), avg.Round(time.Microsecond),
		percentile(sorted, 50).Round(time.Microsecond),
		percentile(sorted, 95).Round(time.Microsecond),
		sorted[len(sorted)-1].Round(time.Microsecond))
}

func run(c *client, mode, proto, localIP, publicBase string, basePort, max, concurrency, reportEvery int, stopOnError bool) []uint64 {
	var next int64
	var stopped int32
	results := make(chan result, concurrency*2)

	var wg sync.WaitGroup
	for range concurrency {
		wg.Go(func() {
			for {
				if atomic.LoadInt32(&stopped) != 0 {
					return
				}
				i := int(atomic.AddInt64(&next, 1) - 1)
				if i >= max {
					return
				}
				path, body := assignRequestFor(mode, proto, localIP, publicBase, basePort, i)
				t0 := time.Now()
				seq, err := c.post(path, body)
				d := time.Since(t0)
				if err != nil && stopOnError {
					atomic.StoreInt32(&stopped, 1)
				}
				results <- result{i: i, seq: seq, dur: d, err: err}
			}
		})
	}
	go func() { wg.Wait(); close(results) }()

	start := time.Now()
	var created []uint64
	var batch []time.Duration
	done := 0
	var firstErr error
	firstErrAt := -1

	for r := range results {
		done++
		if r.err != nil {
			if firstErr == nil {
				firstErr = r.err
				firstErrAt = r.i
			}
			continue
		}
		created = append(created, r.seq)
		batch = append(batch, r.dur)
		if len(batch) >= reportEvery {
			printBatch(len(created), batch, time.Since(start))
			batch = batch[:0]
		}
	}
	if len(batch) > 0 {
		printBatch(len(created), batch, time.Since(start))
	}

	if firstErr != nil {
		fmt.Printf("\nstopped around assignment #%d: %v\n", firstErrAt, firstErr)
		fmt.Printf("successfully assigned %d IPs before the failure\n", len(created))
	} else {
		fmt.Printf("\ncompleted all %d assignments without error\n", len(created))
	}
	return created
}

func deassignAll(c *client, concurrency int, sequences []uint64) {
	var idx int64 = -1
	var failed int64
	var wg sync.WaitGroup
	for range concurrency {
		wg.Go(func() {
			for {
				i := atomic.AddInt64(&idx, 1)
				if i >= int64(len(sequences)) {
					return
				}
				if err := c.deassign(sequences[i]); err != nil {
					atomic.AddInt64(&failed, 1)
				}
			}
		})
	}
	wg.Wait()
	if failed > 0 {
		fmt.Printf("cleanup: %d/%d deassign calls failed\n", failed, len(sequences))
	}
}

func main() {
	baseURL := flag.String("base-url", "http://127.0.0.1:8080", "purwabaya HTTP API base URL")
	sessionID := flag.String("session-id", "benchassign", "X-Session-Id header value")
	mode := flag.String("mode", "host-block", "assignment kind to ramp up: host-block or port")
	max := flag.Int("max", 5000, "stop after this many successful assignments even if nothing failed")
	concurrency := flag.Int("concurrency", 1, "workers driving the ramp-up (1 = strictly sequential, matching a single orchestrator caller)")
	reportEvery := flag.Int("report-every", 100, "print a latency summary every N successful assignments")
	stopOnError := flag.Bool("stop-on-error", true, "stop ramping up as soon as one assign request fails")
	publicBase := flag.String("public-base", "203.0.113.0", "first public IP; each assignment uses the next one in sequence")
	localIP := flag.String("local-ip", "10.0.0.1", "local IP every assignment DNATs to")
	proto := flag.String("proto", "tcp", "protocol for -mode=port")
	basePort := flag.Int("base-port", 20000, "first public/local port for -mode=port; each assignment uses the next one")
	cleanup := flag.Bool("cleanup", true, "deassign everything this run created once it finishes")
	flag.Parse()

	if *mode != "host-block" && *mode != "port" {
		log.Fatalf("-mode must be host-block or port, got %q", *mode)
	}

	c := &client{
		baseURL:   strings.TrimRight(*baseURL, "/"),
		sessionID: *sessionID,
		http:      &http.Client{Timeout: 30 * time.Second},
	}

	fmt.Printf("mode=%s max=%d concurrency=%d report-every=%d stop-on-error=%v\n\n",
		*mode, *max, *concurrency, *reportEvery, *stopOnError)

	created := run(c, *mode, *proto, *localIP, *publicBase, *basePort, *max, *concurrency, *reportEvery, *stopOnError)

	if *cleanup && len(created) > 0 {
		fmt.Printf("\ncleaning up %d assignments...\n", len(created))
		deassignAll(c, *concurrency, created)
	}
}
