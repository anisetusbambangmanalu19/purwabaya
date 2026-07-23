# Manual CLI Test Commands for Counter Feature

Run these commands step by step to test the counter functionality.

---

## Setup

### Build first
```bash
make build
```

**Expected result:**
```
CGO_ENABLED=0 GOWORK=off go build -o purwabaya equnix.asia/purwabaya/cmd/purwabaya
```

### Clean slate
```bash
sudo nft delete table ip purwabaya_nat 2>/dev/null; sudo nft delete table ip purwabaya_filter 2>/dev/null
```

**Expected result:**
> No output (tables deleted or didn't exist)

---

## Test 1: Counter rule rendered in nftables

### Create an assignment
```bash
sudo ./purwabaya assign-host-block --public-ip 203.0.113.50 --local-ip 10.0.0.50
```

**Expected result:**
```json
{
  "id": ddmmyy001
}
```

### Check counter rule exists
```bash
sudo nft list table ip purwabaya_filter | grep "cnt;ip="
```

**Expected result:**
```
ip daddr 203.0.113.50 counter packets 0 bytes 0 comment "cnt;ip=203.0.113.50"
```

---

## Test 2: Multiple IPs have separate counters

### Create second assignment
```bash
sudo ./purwabaya assign-host-block --public-ip 203.0.113.51 --local-ip 10.0.0.51
```

**Expected result:**
```json
{
  "id": ddmmyy002
}
```

### Check both counter rules exist
```bash
sudo nft list table ip purwabaya_filter | grep "cnt;ip="
```

**Expected result (both lines present):**
```
ip daddr 203.0.113.50 counter packets 0 bytes 0 comment "cnt;ip=203.0.113.50"
ip daddr 203.0.113.51 counter packets 0 bytes 0 comment "cnt;ip=203.0.113.51"
```

---

## Test 3: Counter values in JSON format

### Get JSON output with counters
```bash
sudo nft -j list table ip purwabaya_filter | python3 -m json.tool | grep -A2 '"counter"'
```

**Expected result (for each counter rule):**
```json
"counter": {
    "packets": 0,
    "bytes": 0
```

---

## Test 4: Collector daemon creates JSONL file

### Start server with 5 second counter interval (runs in background)
```bash
sudo ./purwabaya serve --counter-interval 5s &
```

**Expected result:**
```
[purwabaya] counter collector started (interval=5s, output=/var/log/purwabaya/counters.json)
[purwabaya] purwabaya HTTP API listening on :8080 (replication mode=eventual, peers=[])
```

### Wait for at least one collection cycle
```bash
sleep 6
```

### Check the counter file
```bash
cat /var/log/purwabaya/counters.json
```

**Expected result (one line per collection, JSONL format):**
```json
{"timestamp":"2026-07-22T12:34:56.789Z","counters":{"203.0.113.50":{"packets":0,"bytes":0},"203.0.113.51":{"packets":0,"bytes":0}}}
```

### Stop the server
```bash
sudo pkill -f "purwabaya serve"
```

**Expected result:**
```
[purwabaya] counter collector stopped
```

---

## Test 5: Verify JSONL is valid JSON

### Parse each line as JSON
```bash
cat /var/log/purwabaya/counters.json | python3 -c "import json,sys; [json.loads(line) for line in sys.stdin]; print('Valid JSONL')"
```

**Expected result:**
```
Valid JSONL
```

---

## Test 6: Deassign removes counter rule

### Check current assignments
```bash
sudo ./purwabaya assigned
```

**Expected result:**
```json
[
  {
    "public_ip": "203.0.113.50",
    "mode": "host_block",
    "assignments": [...],
    "settings": {...}
  },
  {
    "public_ip": "203.0.113.51",
    ...
  }
]
```

### Deassign one IP (use ID ddmmyy002 for 203.0.113.51)
```bash
sudo ./purwabaya deassign --id ddmmyy002
```

**Expected result:**
```json
{
  "status": "ok",
  "cascaded": true
}
```

### Check counter rules - only one should remain
```bash
sudo nft list table ip purwabaya_filter | grep "cnt;ip="
```

**Expected result (only 203.0.113.50 remains):**
```
ip daddr 203.0.113.50 counter packets 0 bytes 0 comment "cnt;ip=203.0.113.50"
```

---

## Test 7: Full cascade removes all counters

### Deassign the last IP
```bash
sudo ./purwabaya deassign --id ddmmyy001
```

**Expected result:**
```json
{
  "status": "ok",
  "cascaded": true
}
```

### Check counter rules - none should exist
```bash
sudo nft list table ip purwabaya_filter 2>&1 | grep "cnt;ip=" || echo "No counter rules (expected)"
```

**Expected result:**
```
No counter rules (expected)
```

---

## Test 8: Server with --no-counters flag

### Recreate an assignment
```bash
sudo ./purwabaya assign-host-block --public-ip 203.0.113.52 --local-ip 10.0.0.52
```

### Remove old counter file
```bash
sudo rm -f /var/log/purwabaya/counters.json
```

### Start server with counters disabled
```bash
sudo ./purwabaya serve --no-counters &
```

**Expected result (no counter collector message):**
```
[purwabaya] purwabaya HTTP API listening on :8080 (replication mode=eventual, peers=[])
```

### Wait and check counter file does not exist
```bash
sleep 3
ls -la /var/log/purwabaya/counters.json 2>&1
```

**Expected result:**
```
ls: cannot access '/var/log/purwabaya/counters.json': No such file or directory
```

### Stop the server
```bash
sudo pkill -f "purwabaya serve"
```

---

## Cleanup

```bash
sudo nft delete table ip purwabaya_nat 2>/dev/null
sudo nft delete table ip purwabaya_filter 2>/dev/null
sudo rm -f /var/log/purwabaya/counters.json
```

**Expected result:**
> No output (cleanup complete)

---

## Summary

| Test | Description | Pass Criteria |
|------|-------------|---------------|
| 1 | Counter rule rendered | `cnt;ip=<IP>` comment in nftables |
| 2 | Multiple IP counters | Each IP has separate counter rule |
| 3 | JSON format | `counter` object with `packets` and `bytes` |
| 4 | Collector daemon | JSONL file created at `/var/log/purwabaya/counters.json` |
| 5 | Valid JSONL | Each line parses as valid JSON |
| 6 | Deassign removes counter | Only deassigned IP's counter removed |
| 7 | Full cascade | All counter rules removed |
| 8 | --no-counters flag | No counter file created |
