# equnix.asia/purwabaya/internal/counter

```text
package counter // import "equnix.asia/purwabaya/internal/counter"

Package counter implements a background daemon that periodically reads nftables
per-IP counters and appends them to a JSON Lines file and/or pushes them to
InfluxDB.

CONSTANTS

const DefaultInterval = 60 * time.Second
    DefaultInterval is the default polling interval.

const DefaultOutputPath = "/var/log/purwabaya/counters.json"
    DefaultOutputPath is the default location for the counter JSONL file.


TYPES

type Collector struct {
	// Has unexported fields.
}
    Collector is the background counter collection daemon.

func New(cfg Config, logger *log.Logger) *Collector
    New creates a new Collector with the given config.

func (c *Collector) Start()
    Start begins the background collection loop. Safe to call multiple times.

func (c *Collector) Stop()
    Stop halts the background collection loop and waits for it to finish.

type Config struct {
	Interval   time.Duration // polling interval (default 60s)
	OutputPath string        // output file path (default /var/log/purwabaya/counters.json)
	InfluxURL  string        // InfluxDB write URL (e.g., http://localhost:8086/write?db=purwabaya)
}
    Config holds the collector configuration.

type IPSnapshot struct {
	Packets uint64 `json:"packets"`
	Bytes   uint64 `json:"bytes"`
}
    IPSnapshot is the counter data for one public IP.

type Record struct {
	Timestamp time.Time             `json:"timestamp"`
	Counters  map[string]IPSnapshot `json:"counters"`
}
    Record is one line of output in the JSONL file.

```
