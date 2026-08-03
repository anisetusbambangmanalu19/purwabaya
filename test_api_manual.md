# Manual API Test Commands for Purwabaya

Run these commands step by step to test the HTTP API.

---

## Setup

### Create the billing checkpoint directory
```bash
sudo mkdir -p /mnt/nvme/billing
```

**Expected result:**
> No output. Needed before starting `serve` — `Restore()` at startup tolerates
> a missing directory (treated as fresh start), but the checkpoint loop's
> periodic write (default every 60s) fails every interval if the directory
> doesn't exist yet.

### Build and start server
```bash
make build
sudo ./purwabaya serve --counter-interval 5s
```

**Expected result:**
```
[purwabaya] counter collector started (interval=5s, output=/var/log/purwabaya/counters.json)
[purwabaya] purwabaya HTTP API listening on :8080 (replication mode=eventual, peers=[])
```

> Interface aliasing (`--wan-iface`) is off by default — Tests 1-16 below
> assume it's **not** set, so assign/deassign only touch nftables, same as
> today. See Test 17 for `--wan-iface` specifically.

### Get session ID (required for all requests)
```bash
curl -X POST http://192.168.8.90:8080/api/v1/session
```

**Expected result:**
```json
{
  "session_id": "a1b2c3d4e5f6..."
}
```

### Set session variable (use your actual session_id)
```bash
export SID="<paste_session_id_here>"
```

---

## Test 1: Assign host-passthru

```bash
curl -X POST http://192.168.8.90:8080/api/v1/assign/host-passthru \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.93","local_ip":"10.10.0.2","user_id":101}'
```

**Expected result (response now returns `sequence`, not `id`):**
```json
{
  "sequence": 1
}
```

---

## Test 2: Assign host-block

```bash
curl -X POST http://192.168.8.90:8080/api/v1/assign/host-block \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.94","local_ip":"10.10.0.3","user_id":102}'
```

**Expected result:**
```json
{
  "sequence": 2
}
```

---

## Test 3: Assign port

```bash
curl -X POST http://192.168.8.90:8080/api/v1/assign/port \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.95","public_port":8080,"local_ip":"10.10.0.4","local_port":80,"proto":"tcp","user_id":103}'
```

**Expected result:**
```json
{
  "sequence": 3
}
```

---

## Test 4: List assigned IPs

```bash
curl -H "X-Session-Id: $SID" http://192.168.8.90:8080/api/v1/assigned
```

**Expected result (each assignment inside `assignments` now also carries the `user_id` sent at assign time, e.g. `"user_id": 101`):**
```json
[
  {
    "public_ip": "192.168.8.93",
    "mode": "host_passthru",
    "assignments": [...],
    "settings": {...}
  },
  {
    "public_ip": "192.168.8.94",
    "mode": "host_block",
    "assignments": [...],
    "settings": {...}
  },
  {
    "public_ip": "192.168.8.95",
    "mode": "port",
    "assignments": [...],
    "settings": {...}
  }
]
```

---

## Test 5: Whitelist (for host-block IP)

```bash
curl -X POST http://192.168.8.90:8080/api/v1/firewall/whitelist \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.94","source_ip":"192.168.8.1","port":22}'
```

**Expected result:**
```json
{
  "id": 4
}
```

---

## Test 6: Blacklist

```bash
curl -X POST http://192.168.8.90:8080/api/v1/firewall/blacklist \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.93","source_ip":"10.0.0.100","port":0}'
```

**Expected result:**
```json
{
  "id": 5
}
```

---

## Test 7: List firewall rules

```bash
curl -H "X-Session-Id: $SID" "http://192.168.8.90:8080/api/v1/firewall?public_ip=192.168.8.94"
```

**Expected result:**
```json
[
  {
    "id": 4,
    "public_ip": "192.168.8.94",
    "source_ip": "192.168.8.1",
    "port": 22,
    "action": "whitelist",
    "auto_created": false,
    "created_at": "..."
  }
]
```

---

## Test 8: Set rate limit

```bash
curl -X POST http://192.168.8.90:8080/api/v1/rate-limit \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.93","rate":1000,"burst":500}'
```

**Expected result:**
```json
{
  "status": "ok"
}
```

---

## Test 9: Enable logging

```bash
curl -X POST http://192.168.8.90:8080/api/v1/logging \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.93","enabled":true}'
```

**Expected result:**
```json
{
  "status": "ok"
}
```

---

## Test 10: Verify settings applied

```bash
curl -H "X-Session-Id: $SID" http://192.168.8.90:8080/api/v1/assigned | python3 -m json.tool
```

**Expected result (check 192.168.8.93 settings):**
```json
{
  "public_ip": "192.168.8.93",
  "settings": {
    "public_ip": "192.168.8.93",
    "rate_limit_pps": 1000,
    "rate_burst": 500,
    "logging_on": true
  }
}
```

---

## Test 11: Deassign

```bash
# Deassign port assignment (sequence 3, from Test 3's response)
curl -X POST http://192.168.8.90:8080/api/v1/deassign \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"sequence":3}'
```

**Expected result:**
```json
{
  "status": "ok",
  "cascaded": true
}
```

---

## Test 12: Missing session ID (error case)

```bash
curl -X POST http://192.168.8.90:8080/api/v1/assign/host-passthru \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.99","local_ip":"10.10.0.99"}'
```

**Expected result:**
```json
{
  "error": "X-Session-Id header required",
  "code": "ERR_SESSION_REQUIRED"
}
```

---

## Test 13: Invalid IP (error case)

```bash
curl -X POST http://192.168.8.90:8080/api/v1/assign/host-passthru \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"invalid-ip","local_ip":"10.10.0.2"}'
```

**Expected result:**
```json
{
  "error": "invalid public IP: invalid-ip",
  "code": "ERR_INVALID_PARAM"
}
```

---

## Test 14: Not found (error case)

```bash
curl -X POST http://192.168.8.90:8080/api/v1/deassign \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"sequence":9999}'
```

**Expected result (RuleMapping never had 9999 stored, so this now fails at the sequence lookup, before ever reaching Manager.Deassign):**
```json
{
  "error": "sequence 9999 not found",
  "code": "ERR_NOT_FOUND"
}
```

---

## Test 15: Deassigning the same sequence twice (RuleMapping cleanup check)

```bash
# Assign, note the returned sequence
curl -X POST http://192.168.8.90:8080/api/v1/assign/host-block \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.96","local_ip":"10.10.0.5","user_id":104}'
# => {"sequence": N}

# First deassign: succeeds
curl -X POST http://192.168.8.90:8080/api/v1/deassign \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"sequence":N}'
```

**Expected result (first call):**
```json
{
  "status": "ok",
  "cascaded": true
}
```

```bash
# Second deassign of the SAME sequence: RuleMapping entry was deleted after the
# first successful deassign, so this now 404s instead of "assignment not found"
curl -X POST http://192.168.8.90:8080/api/v1/deassign \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"sequence":N}'
```

**Expected result (second call):**
```json
{
  "error": "sequence N not found",
  "code": "ERR_NOT_FOUND"
}
```

---

## Test 16: GET /billing

```bash
curl -H "X-Session-Id: $SID" http://192.168.8.90:8080/api/v1/billing
```

**Expected result (array of per-user totals, sorted by user_id; only populated once the egress collect loop has run at least once — see `--counter-interval` on `serve`):**
```json
[
  {"user_id": 101, "bytes_egress": 0},
  {"user_id": 102, "bytes_egress": 0}
]
```

### Filtered by a single user_id
```bash
curl -H "X-Session-Id: $SID" "http://192.168.8.90:8080/api/v1/billing?user_id=101"
```

**Expected result:**
```json
[
  {"user_id": 101, "bytes_egress": 0}
]
```

### Invalid user_id (error case)
```bash
curl -H "X-Session-Id: $SID" "http://192.168.8.90:8080/api/v1/billing?user_id=notanumber"
```

**Expected result:**
```json
{
  "error": "invalid user_id: notanumber",
  "code": "ERR_INVALID_PARAM"
}
```

> Note: `bytes_egress` reads 0 until real egress traffic actually flows through an assigned IP and the collect loop (`billingCounter.StartEgressCollectLoop`, same interval as `--counter-interval`) polls it — the named nftables counter itself (`egress_<sequence>`) can be inspected directly with `sudo nft list counter ip purwabaya_filter egress_<sequence>` for a quicker sanity check that traffic is being counted at all.

---

## Test 17: Interface aliasing (`--wan-iface`, opt-in — separate server run)

This test needs the server restarted with `--wan-iface` set, so run it on
its own (stop any server from Tests 1-16 first: `sudo pkill purwabaya`).
Use a throwaway interface so nothing real is touched:

```bash
sudo ip link add pwtest0 type dummy
sudo ip link set pwtest0 up
sudo ./purwabaya serve --wan-iface pwtest0
```

```bash
curl -X POST http://192.168.8.90:8080/api/v1/session
export SID="<paste_session_id_here>"

curl -X POST http://192.168.8.90:8080/api/v1/assign/host-block \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.97","local_ip":"10.10.0.10","user_id":105}'
# => {"sequence": N}

ip addr show pwtest0
```

**Expected result:** the assign response is the usual `{"sequence": N}`,
and `pwtest0` now lists `192.168.8.97/32`.

```bash
curl -X POST http://192.168.8.90:8080/api/v1/deassign \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"sequence":N}'

ip addr show pwtest0
```

**Expected result:** `{"status": "ok", "cascaded": true}`, and
`192.168.8.97` is gone from `pwtest0`.

```bash
# cleanup
sudo pkill purwabaya
sudo ip link delete pwtest0
```

> Also worth checking: assigning the same public IP twice in a row (or
> restarting purwabaya with the IP still assigned) must not error just
> because the alias already exists — `AddAlias`/`DelAlias` are idempotent
> by design (`internal/ipalias`).

---

## Cleanup

```bash
# Deassign all remaining IPs
curl -H "X-Session-Id: $SID" http://192.168.8.90:8080/api/v1/assigned
# Note the sequences (assignment ids) and deassign each one

curl -X POST http://192.168.8.90:8080/api/v1/deassign \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"sequence":<SEQUENCE>}'

# Stop server
sudo pkill purwabaya

# Clean counter + billing checkpoint files
sudo rm -f /var/log/purwabaya/counters.json
sudo rm -f /mnt/nvme/billing/checkpoint.gob
```

---

## Summary

| Test | Endpoint | Method | Pass Criteria |
|------|----------|--------|---------------|
| 1 | `/assign/host-passthru` | POST | Request takes `user_id`; returns `{"sequence": N}` |
| 2 | `/assign/host-block` | POST | Request takes `user_id`; returns `{"sequence": N}` |
| 3 | `/assign/port` | POST | Request takes `user_id`; returns `{"sequence": N}` |
| 4 | `/assigned` | GET | Returns array of assignments, each with `user_id` |
| 5 | `/firewall/whitelist` | POST | Returns `{"id": N}` (unchanged — not in scope of billing rework) |
| 6 | `/firewall/blacklist` | POST | Returns `{"id": N}` (unchanged) |
| 7 | `/firewall?public_ip=X` | GET | Returns array of ACL entries |
| 8 | `/rate-limit` | POST | Returns `{"status": "ok"}` |
| 9 | `/logging` | POST | Returns `{"status": "ok"}` |
| 10 | `/assigned` | GET | Settings reflect rate-limit/logging |
| 11 | `/deassign` | POST | Request takes `sequence` (was `id`); returns `{"status": "ok", "cascaded": bool}` |
| 12 | Missing X-Session-Id | POST | Returns ERR_SESSION_REQUIRED |
| 13 | Invalid IP | POST | Returns ERR_INVALID_PARAM |
| 14 | Unknown sequence | POST | Returns ERR_NOT_FOUND — "sequence N not found" (RuleMapping lookup, not Manager) |
| 15 | Deassign same sequence twice | POST | Second call 404s — RuleMapping entry removed after first success |
| 16 | `/billing` | GET | Returns per-user_id egress totals; `?user_id=N` filters; invalid `user_id` returns ERR_INVALID_PARAM |
| 17 | `--wan-iface` (serve flag) | POST/GET | Assign adds `<ip>/32` to the interface, deassign removes it; off by default |
