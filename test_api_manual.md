# Manual API Test Commands for Purwabaya

Run these commands step by step to test the HTTP API.

---

## Setup

### (Optional) Create the billing checkpoint directory ahead of time
```bash
sudo mkdir -p /mnt/nvme/billing
```

**Expected result:**
> No output. Not actually required anymore — `OpenCheckpointLog` creates
> the directory automatically if it's missing — but doing it upfront
> means the very first checkpoint write doesn't have to.

### Build and start server

Session auth is on by default now — the rest of this file predates that
and walks through the no-op-passthrough path only, so disable it with
`PURWABAYA_SESSION_AUTH=0` for these commands to work as written:
```bash
make build
sudo PURWABAYA_SESSION_AUTH=0 ./purwabaya serve --counter-interval 5s
```

**Expected result:**
```
<date> <time> counter collector started (interval=5s, output=/var/log/purwabaya/counters.json)
<date> <time> purwabaya HTTP API listening on :8080 (replication mode=eventual, peers=[])
```

### Get a session ID

`$PURWABAYA_SESSION_AUTH=0` is set in the command above, so
`X-Session-Id` isn't actually required or checked by anything below —
every `curl` in this file still sends it purely so the audit log
(`--log-file`) has something meaningful in its `session=` field, not
because a request would be rejected without it. Testing real session
auth (the default — encrypted session creation via `/session`) isn't
covered in this file yet.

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

## Test 11: GET /billing

```bash
curl -H "X-Session-Id: $SID" http://192.168.8.90:8080/api/v1/billing
```

**Expected result (array of per-user totals, sorted by user_id; only populated once a checkpoint tick has collected at least once — see `--checkpoint-interval` on `serve`, or force one with `POST /billing/checkpoint`, Test 18b):**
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

> Note: `bytes_egress` reads 0 until real egress traffic actually flows through an assigned IP and a checkpoint tick (`Counter.Checkpoint`, driven by `--checkpoint-interval`, not `--counter-interval` — that flag now only drives the unrelated ingress counter in `internal/counter`) collects it — the named nftables counter itself (`egress_<sequence>`) can be inspected directly with `sudo nft list counter ip purwabaya_filter egress_<sequence>` for a quicker sanity check that traffic is being counted at all.

---

## Test 12: Deassign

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

## Test 13: Missing session ID (error case)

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

## Test 14: Invalid IP (error case)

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

## Test 15: Not found (error case)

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

## Test 16: Deassigning the same sequence twice (RuleMapping cleanup check)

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

## Test 17: Allow ping only (`/assign/port` with `proto=icmp`)

Whitelist/blacklist can't scope to ICMP specifically — `ACLEntry` has no
`proto` field, so a port-scoped ACL entry only ever renders as tcp+udp
(`portMatches` in `internal/nftx/render.go`), and a `port: 0` entry opens
*everything*, not just ping. The only precise way to allow just ICMP is a
port-type assignment with `proto: "icmp"` — `public_port`/`local_port`
must both be `0` (icmp has no ports).

```bash
curl -X POST http://192.168.8.90:8080/api/v1/assign/port \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.102","public_port":0,"local_ip":"10.10.0.15","local_port":0,"proto":"icmp","user_id":110}'
```

**Expected result:**
```json
{
  "sequence": N
}
```

```bash
# Verify the rendered rules directly
sudo nft list table ip purwabaya_nat | grep icmp
sudo nft list table ip purwabaya_filter | grep icmp
```

**Expected result:** one `ip protocol icmp dnat to 10.10.0.15` line in
`purwabaya_nat`'s `prerouting` chain, one `ip protocol icmp snat to
192.168.8.102` in `postrouting`, and one `ip protocol icmp accept` in
`purwabaya_filter`'s `inbound` chain — no port match on any of them.

```bash
# From a real client that can route to 192.168.8.102:
ping -c 3 192.168.8.102
```

**Expected result:** replies come back — DNAT forwards the echo request
to `10.10.0.15` (which must itself actually respond to ICMP), SNAT
rewrites the reply's source back to `192.168.8.102` so it looks like it
came from the public IP.

---

## Test 18: Billing checkpoint restore (`POST /billing/restore`)

Restore normally only happens once, automatically, at `serve` startup
(`billingCounter.Restore(*checkpointPath)`). This endpoint re-triggers it
on demand, on an already-running server, always from the server's
configured `--checkpoint-path` — the request body can't override it.

```bash
# Let at least one checkpoint interval pass first so the file exists
# (default every 1m — pass a shorter --checkpoint-interval to serve
# for this test, e.g. 5s, if even a minute is too long to wait).
ls -la /mnt/nvme/billing/checkpoint.gob

curl -X POST http://192.168.8.90:8080/api/v1/billing/restore \
  -H "X-Session-Id: $SID"
```

**Expected result:**
```json
{
  "status": "ok"
}
```

**Expected result (restore replaces, doesn't merge):** `GET /billing`
right after should reflect exactly what's in `checkpoint.gob` — if any
egress accumulated in memory since the last checkpoint write hadn't been
flushed to disk yet, this call throws that unflushed portion away.

```bash
# Error case: point --checkpoint-path at a corrupt/unreadable file, restart
# serve so the flag takes effect, then call restore again
curl -X POST http://192.168.8.90:8080/api/v1/billing/restore \
  -H "X-Session-Id: $SID"
```

**Expected result:**
```json
{
  "error": "restore checkpoint: restore: decode ...: ...",
  "code": "ERR_INTERNAL"
}
```

## Test 18b: Billing checkpoint on demand (`POST /billing/checkpoint`)

Triggers the exact same cycle the background loop runs every
`--checkpoint-interval`: rebuilds the ledger from the live kernel
counters, unconditionally resets every counter in the table at once
(`nft reset counters table` — also resets the unrelated ingress counters
`internal/counter` polls), appends the snapshot to `checkpoint.gob`,
then — if `--checkpoint-tcp-addr` is set (default
`dev.caraka.cloud:9280`, experimental) — pushes *everything currently
pending* in `checkpoint.gob` (this tick's entry plus any earlier ones
still undelivered) over raw TCP in one request (see
`internal/billing/pushtcp.go`). Useful to force a checkpoint immediately
instead of waiting out a full (default `1m`) interval.

```bash
curl -X POST http://192.168.8.90:8080/api/v1/billing/checkpoint \
  -H "X-Session-Id: $SID"
```

**Expected result:**
```json
{
  "status": "ok"
}
```

Confirm it actually ran: `GET /billing` should read back near-zero egress
right away for whatever assignments were just snapshotted — the counter
flush always happens, regardless of the push outcome. What differs is
`checkpoint.gob` itself:

- **Push succeeded** — the file gets cleared (`ls -la
  /mnt/nvme/billing/checkpoint.gob` shows size back near 0). It's an
  outbox, not a permanent history: once delivered, there's nothing left
  to keep locally.
- **Push failed** (check the server log for `checkpoint: tcp push
  failed, will retry next checkpoint`) — the file is left alone, size
  grew instead of clearing. The next checkpoint (on-demand or the
  background tick) will retry with this entry still included, bundled
  with whatever new one it appends.

(There used to also be a separate HTTP push here, with no CLI flag for
it — `internal/billing/push.go` — pulled out of `Counter.Checkpoint`'s
active flow, then deleted outright at explicit request; the file no
longer exists in this repo.)

```bash
# Error case: server started with a checkpoint dir it couldn't create/open
# (checkpointing disabled for this run — see cmdServe's startup log)
curl -X POST http://192.168.8.90:8080/api/v1/billing/checkpoint \
  -H "X-Session-Id: $SID"
```

**Expected result:**
```json
{
  "error": "checkpointing is disabled for this run",
  "code": "ERR_INTERNAL"
}
```

---

## Test 19: Replication (`--replicas`, "mainwall" peers — needs two separate hosts)

Replication forwards every mutating call to peer node(s) so their
nftables state stays in sync. Testing it meaningfully needs two
genuinely independent hosts (or VMs/network namespaces), each with its
own nftables ruleset — two `purwabaya serve` processes on the *same*
host would both mutate the exact same shared kernel ruleset (there's
only one nftables ruleset per network namespace), so a same-host test
doesn't actually exercise this; the "replica" apply would just collide
with whatever the "primary" already wrote to the identical table.

Below, `PRIMARY_HOST` = `192.168.8.90` (the server used in Tests 1-16),
`REPLICA_HOST` = a second machine/VM's address — substitute your own.

### 0. Bootstrap on startup (pre-existing state gets caught up automatically)

This has to run *before* replication is ever configured, so it needs its
own sequence — do this first, before "Start the replica"/"Start the
primary" below.

```bash
# PRIMARY_HOST, no --replicas yet:
sudo PURWABAYA_SESSION_AUTH=0 ./purwabaya serve --node-id 1
curl -X POST http://192.168.8.90:8080/api/v1/session
export SID="<paste_session_id_here>"

curl -X POST http://192.168.8.90:8080/api/v1/assign/host-block \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.101","local_ip":"10.10.0.14","user_id":109}'
# => {"sequence": N} — this assignment now exists ONLY on the primary,
# replication was never configured when it was made

sudo pkill purwabaya
```

```bash
# REPLICA_HOST, fresh, no prior state:
sudo PURWABAYA_SESSION_AUTH=0 ./purwabaya serve --node-id 2
```

```bash
# PRIMARY_HOST again, NOW with --replicas set for the first time:
sudo PURWABAYA_SESSION_AUTH=0 ./purwabaya serve --replicas http://REPLICA_HOST:8080 --mode eventual --node-id 1

# without calling /resync or anything else manually:
curl -H "X-Session-Id: $SID" http://REPLICA_HOST:8080/api/v1/assigned
```

**Expected result:** `192.168.8.101` (sequence `N` from before) shows up
on the replica automatically, within a few seconds of the primary
starting — `bootstrapReplicas` replayed it in the background at startup,
nobody had to call `/resync` or manually re-create it.

```bash
# restart the primary once more (replica already caught up this time)
sudo pkill purwabaya
sudo PURWABAYA_SESSION_AUTH=0 ./purwabaya serve --replicas http://REPLICA_HOST:8080 --mode eventual --node-id 1
```

**Expected result:** no errors, no duplicate assignment on the replica —
bootstrap re-runs every startup but is idempotent (the replica just
returns `409` for an assignment it already has, which is treated as
success, not logged as a failure).

Both nodes are now up and connected (primary with `--replicas` pointed at
the replica, from the last step above) — continue directly to the tests
below on this same pair, no need to restart either one.

### 1. Basic replication
```bash
curl -X POST http://192.168.8.90:8080/api/v1/session
export SID="<paste_session_id_here>"

curl -X POST http://192.168.8.90:8080/api/v1/assign/host-block \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.98","local_ip":"10.10.0.11","user_id":106}'
# => {"sequence": N}

curl -H "X-Session-Id: $SID" http://REPLICA_HOST:8080/api/v1/assigned
```

**Expected result:** `192.168.8.98` shows up on the replica too, with the
same `sequence`/ID the primary generated (`X-Assigned-Id` keeps them in
sync). The same `$SID` works on the replica without creating a separate
session there — `X-Session-Id` is presence-only, not real auth.

### 2. Loop prevention

Configure the replica with its own `--replicas http://PRIMARY_HOST:8080`
(pointing back at the primary) and repeat an assign on the primary. It
must **not** bounce back and forth forever — the replica sees
`X-Replicated-From` on the forwarded request and skips re-forwarding it.

### 3. Eventual mode: failure + resync
```bash
# stop the replica process, then on the primary:
curl -X POST http://192.168.8.90:8080/api/v1/assign/host-block \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.99","local_ip":"10.10.0.12","user_id":107}'
# primary still returns 200 immediately — eventual mode never blocks on the peer

curl -H "X-Session-Id: $SID" http://192.168.8.90:8080/api/v1/sync-status
```

**Expected result:** a pending entry for `http://REPLICA_HOST:8080` with
`attempts` exhausted and a `last_error`.

```bash
# restart the replica process, then:
curl -X POST http://192.168.8.90:8080/api/v1/resync \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"replica":"http://REPLICA_HOST:8080"}'

curl -H "X-Session-Id: $SID" http://192.168.8.90:8080/api/v1/sync-status
```

**Expected result:** resync returns `{"status": "ok"}`, and the pending
entry from the previous step is gone from `sync-status` afterward.

### 4. Strict mode: a replica failure blocks the primary too
```bash
# restart the primary with --mode strict, stop the replica, then:
curl -X POST http://192.168.8.90:8080/api/v1/assign/host-block \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.100","local_ip":"10.10.0.13","user_id":108}'
```

**Expected result:** `502` with `{"error": "...", "code":
"ERR_REPLICA_SYNC"}` — unlike eventual mode, a failed replica push fails
the primary's own call too.

---

## Test 20: TCP pipe logging (`--pipe-snapshot-path`/`--pipe-transaction-path`)

Needs a real kernel and `journalctl` access (run as root, same as
everything else here). Restart the server with pipe logging pointed at a
scratch location:

```bash
sudo mkdir -p /tmp/pipelog-test
sudo PURWABAYA_SESSION_AUTH=0 ./purwabaya serve \
  --pipe-snapshot-path /tmp/pipelog-test/snapshot.gob --pipe-snapshot-interval 5s \
  --pipe-transaction-path /tmp/pipelog-test/transactions.gob
```

Assign a host-block/passthru IP (Test 1/2 style), then generate a real
TCP connection through it and explicitly close it:

```bash
# from a client that can reach the assigned public IP:
nc 192.168.8.93 80   # or any port the assignment forwards; Ctrl-C to close after connecting
```

```bash
sudo journalctl -k | grep -E "PWSYN|PWFIN"
```

**Expected result:** one `PWSYN: ` line when the connection opens, one
`PWFIN: ` line when it closes, both carrying `SRC=`/`DST=`/`SPT=`/`DPT=`
matching the client and the assigned public IP.

```bash
# while the nc session is still open (before Ctrl-C), after one
# snapshot interval has passed:
ls -la /tmp/pipelog-test/snapshot.gob
```

**Expected result:** `snapshot.gob` exists and is non-empty while `nc` is
still connected (it contains the pipe as a `LivePipe`); after closing the
session and waiting past `--pipe-snapshot-interval` again, the next
snapshot no longer lists it. There's no standalone inspector CLI for
this file (the earlier `cmd/dumpcheckpoint` — which decoded the billing
checkpoint file — was removed outright, not kept around for other
formats) — a quick throwaway Go program calling `pipelog.Tracker.Restore`
(or, for the billing checkpoint file, `billing.DecodeCheckpointEntries`)
and printing the result is the way to actually decode either file if you
need to see the contents, not just confirm size/mtime changes.

```bash
ls -la /tmp/pipelog-test/transactions.gob
```

**Expected result:** the transaction file gains exactly one `Transaction`
record after the `nc` session closes (start/end timestamp, client IP,
public IP, ports) — file only grows, never shrinks (append-only).

```bash
# Deassign the IP, confirm the log rules go away too
sudo nft list table ip purwabaya_filter | grep -E "PWSYN|PWFIN"
# (before deassign: two lines, one per rule; after deassign: none)
```

```bash
sudo rm -rf /tmp/pipelog-test
```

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
| 11 | `/billing` | GET | Returns per-user_id egress totals; `?user_id=N` filters; invalid `user_id` returns ERR_INVALID_PARAM |
| 12 | `/deassign` | POST | Request takes `sequence` (was `id`); returns `{"status": "ok", "cascaded": bool}` |
| 13 | Missing X-Session-Id | POST | Returns ERR_SESSION_REQUIRED |
| 14 | Invalid IP | POST | Returns ERR_INVALID_PARAM |
| 15 | Unknown sequence | POST | Returns ERR_NOT_FOUND — "sequence N not found" (RuleMapping lookup, not Manager) |
| 16 | Deassign same sequence twice | POST | Second call 404s — RuleMapping entry removed after first success |
| 17 | `/assign/port` `proto=icmp` | POST | Allows ping only — whitelist/blacklist can't scope to ICMP (no proto field), port=0/port-scoped ACL either opens everything or excludes icmp entirely |
| 18 | `/billing/restore` | POST | Reloads ledger from `--checkpoint-path` on demand; replaces (doesn't merge) in-memory data; corrupt file returns ERR_INTERNAL |
| 18b | `/billing/checkpoint` | POST | Triggers a checkpoint on demand (snapshot + unconditional counter reset + optional TCP outbox push of all pending entries), same as the background loop; failed push leaves the file for retry, doesn't undo the reset; ERR_INTERNAL if checkpointing is disabled for this run |
| 19 | `--replicas`/`/sync-status`/`/resync` | POST/GET | Bootstrap replays pre-existing state to a new peer automatically on startup (idempotent, 409-tolerant); replica gets the same ID; no re-forward loop; eventual mode fails soft + resyncs; strict mode fails the primary too. Needs two separate hosts. |
| 20 | `--pipe-snapshot-path`/`--pipe-transaction-path` | n/a | PWSYN/PWFIN logged on connection open/close; snapshot has live pipes, transaction log gets a record on close; both rules removed on deassign |
