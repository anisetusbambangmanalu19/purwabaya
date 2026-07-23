// Package counter implements a background daemon that periodically
// reads nftables per-IP counters and appends them to a JSON Lines file
// and/or pushes them to InfluxDB.
package counter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"equnix.asia/purwabaya/internal/nftx"
)

// DefaultOutputPath is the default location for the counter JSONL file.
const DefaultOutputPath = "/var/log/purwabaya/counters.json"

// DefaultInterval is the default polling interval.
const DefaultInterval = 60 * time.Second

// Record is one line of output in the JSONL file.
type Record struct {
	Timestamp time.Time             `json:"timestamp"`
	Counters  map[string]IPSnapshot `json:"counters"`
}

// IPSnapshot is the counter data for one public IP.
type IPSnapshot struct {
	Packets uint64 `json:"packets"`
	Bytes   uint64 `json:"bytes"`
}

// Config holds the collector configuration.
type Config struct {
	Interval   time.Duration // polling interval (default 60s)
	OutputPath string        // output file path (default /var/log/purwabaya/counters.json)
	InfluxURL  string        // InfluxDB write URL (e.g., http://localhost:8086/write?db=purwabaya)
}

// Collector is the background counter collection daemon.
type Collector struct {
	cfg        Config
	logger     *log.Logger
	httpClient *http.Client

	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	done    chan struct{}
}

// New creates a new Collector with the given config.
func New(cfg Config, logger *log.Logger) *Collector {
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}
	if cfg.OutputPath == "" {
		cfg.OutputPath = DefaultOutputPath
	}
	if logger == nil {
		logger = log.New(os.Stderr, "[counter] ", log.LstdFlags)
	}
	return &Collector{
		cfg:    cfg,
		logger: logger,
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
		},
	}
}

// Start begins the background collection loop. Safe to call multiple times.
func (c *Collector) Start() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.running {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.done = make(chan struct{})
	c.running = true

	go c.loop(ctx)
	c.logger.Printf("counter collector started (interval=%s, output=%s)", c.cfg.Interval, c.cfg.OutputPath)
}

// Stop halts the background collection loop and waits for it to finish.
func (c *Collector) Stop() {
	c.mu.Lock()
	if !c.running {
		c.mu.Unlock()
		return
	}
	c.cancel()
	done := c.done
	c.mu.Unlock()

	<-done
	c.logger.Printf("counter collector stopped")
}

func (c *Collector) loop(ctx context.Context) {
	defer close(c.done)
	defer func() {
		c.mu.Lock()
		c.running = false
		c.mu.Unlock()
	}()

	ticker := time.NewTicker(c.cfg.Interval)
	defer ticker.Stop()

	// Collect immediately on start
	c.collect()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.collect()
		}
	}
}

func (c *Collector) collect() {
	counters, err := nftx.LoadCounters()
	if err != nil {
		c.logger.Printf("error loading counters: %v", err)
		return
	}

	if len(counters) == 0 {
		return // no managed IPs, skip writing empty record
	}

	now := time.Now().UTC()
	record := Record{
		Timestamp: now,
		Counters:  make(map[string]IPSnapshot, len(counters)),
	}
	for ip, cnt := range counters {
		record.Counters[ip] = IPSnapshot{
			Packets: cnt.Packets,
			Bytes:   cnt.Bytes,
		}
	}

	// Write to JSONL file
	if c.cfg.OutputPath != "" {
		if err := c.appendRecord(record); err != nil {
			c.logger.Printf("error writing record: %v", err)
		}
	}

	// Push to InfluxDB
	if c.cfg.InfluxURL != "" {
		if err := c.pushToInflux(counters, now); err != nil {
			c.logger.Printf("error pushing to influxdb: %v", err)
		}
	}
}

func (c *Collector) appendRecord(r Record) error {
	// Ensure directory exists
	dir := filepath.Dir(c.cfg.OutputPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	f, err := os.OpenFile(c.cfg.OutputPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()

	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	_, err = f.Write(line)
	return err
}

// pushToInflux sends counter data to InfluxDB using the line protocol.
// Format: ip_counters,public_ip=<ip> packets=<n>i,bytes=<n>i <timestamp_ns>
func (c *Collector) pushToInflux(counters map[string]nftx.IPCounter, ts time.Time) error {
	var buf bytes.Buffer
	tsNano := ts.UnixNano()

	for ip, cnt := range counters {
		// InfluxDB line protocol: measurement,tag=value field=value timestamp
		line := fmt.Sprintf("ip_counters,public_ip=%s packets=%di,bytes=%di %d\n",
			ip, cnt.Packets, cnt.Bytes, tsNano)
		buf.WriteString(line)
	}

	req, err := http.NewRequest("POST", c.cfg.InfluxURL, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("influxdb returned status %d", resp.StatusCode)
	}

	return nil
}
