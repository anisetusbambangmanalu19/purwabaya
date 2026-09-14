# Manual Test Scenario: Billing Checkpoint Push to Caraka Cloud

Focused test for `internal/billing/pushtcp.go`'s `PushConn.Push` — the
checkpoint push that sends the checkpoint log's own raw bytes (see
`CheckpointLog.ReadBytes`) to Caraka Cloud's dev raw-TCP ingest listener,
`--checkpoint-tcp-addr` (default `dev.caraka.cloud:9280`), over a
persistent TCP connection (dialed once, reused across checkpoint ticks —
see `PushConn`) as-is (no extra wrapping added by the push itself), then
reads back a single newline-terminated response line. The payload is
*not* a bare gob stream:
it's one or more repetitions of a 4-byte big-endian length prefix
followed by that many bytes of a self-contained gob encoding of one
`billing.CheckpointEntry` — see `CheckpointLog`'s doc comment in
`internal/billing/checkpoint.go` for why each entry carries its own gob
type info instead of sharing one continuous stream. This is a
Go-specific binary format, not JSON — the receiving side needs to read
the length prefix, then run a fresh `encoding/gob` decoder over just
those bytes, once per entry, looping until the connection is done. Hits
the real dev endpoint directly — the point of this test is to see what
Caraka Cloud actually responds with, not to simulate it.

> The HTTP variant of this push (`internal/billing/push.go`'s
> `PushCheckpoint`) was pulled out of `Counter.Checkpoint`'s active flow
> and replaced by the TCP push below, then deleted outright at explicit
> request — the file no longer exists in this repo. The TCP push is
> what's actually wired in and what this file tests.

This is separate from `test_api_manual.md`'s Test 18/18b, which cover
`/billing/restore` and `/billing/checkpoint` generically — this file drills
into the push behavior specifically, including the real response from the
receiving side.

**A subtlety worth knowing before you start:** `Counter.Checkpoint` collects
a fresh snapshot from the live kernel counters *first*, then resets the
kernel counters, but never touches the in-memory ledger (`Counter.data`)
itself as part of that reset — only the *next* collect (i.e. the next
checkpoint tick) will read the now-zeroed kernel counters and overwrite the
ledger with zeros. So `GET /billing` called right after a checkpoint still
shows the totals from the snapshot that checkpoint just took, not zero; it
only reads back zero once a *subsequent* checkpoint has run with no new
traffic in between. Test C below walks through this explicitly.

---

## Setup

### 1. Build and start purwabaya

`--checkpoint-tcp-addr` doesn't need to be passed explicitly — it already
defaults to the dev Caraka Cloud endpoint. The interval is shortened here
so the background loop gives you ticks quickly during the test, on top of
the on-demand `POST /billing/checkpoint` trigger used below.

Session auth is on by default; disabled here since this file's `/session`
call and `$SID` usage below are the simple presence-only flow, not the
real encrypted-session one:

```bash
make build
sudo PURWABAYA_SESSION_AUTH=0 ./purwabaya serve --checkpoint-interval 15s
```

**Expected result:**
```
<date> <time> counter collector started (interval=60s, output=/var/log/purwabaya/counters.json)
<date> <time> purwabaya HTTP API listening on :8080 (replication mode=eventual, peers=[])
```

### 2. Get a session ID

```bash
curl -X POST http://192.168.8.90:8080/api/v1/session
export SID="<paste_session_id_here>"
```

---

## Test A: Assign + generate real egress traffic

Push only has something meaningful to send once at least one assignment
has non-zero egress. Assign a host-passthru IP and drive some traffic
through it.

```bash
curl -X POST http://192.168.8.90:8080/api/v1/assign/host-passthru \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"public_ip":"192.168.8.93","local_ip":"10.10.0.2","user_id":101}'
```

**Expected result:**
```json
{
  "sequence": 1
}
```

Generate some egress through it (adjust to whatever `10.10.0.2` actually
serves in your test setup):

```bash
curl http://192.168.8.93/ -o /dev/null
```

Trigger a checkpoint on demand so you don't have to wait out the full
`--checkpoint-interval` — this collects the traffic you just generated into
the ledger (and, as a side effect, already resets the kernel counter and
attempts a push; that's fine, Test B below re-triggers it deliberately for
a cleanly correlated log line):

```bash
curl -X POST http://192.168.8.90:8080/api/v1/billing/checkpoint \
  -H "X-Session-Id: $SID"

curl -H "X-Session-Id: $SID" http://192.168.8.90:8080/api/v1/billing
```

**Expected result (non-zero `bytes_egress` for user 101):**
```json
[
  {"user_id": 101, "bytes_egress": 1284}
]
```

If it's still `0`, generate more traffic and checkpoint again — the push
test below is only meaningful with at least one non-zero row.

---

## Test B: Trigger a checkpoint and see what Caraka Cloud responds

```bash
curl http://192.168.8.93/ -o /dev/null

curl -X POST http://192.168.8.90:8080/api/v1/billing/checkpoint \
  -H "X-Session-Id: $SID"
```

**Expected result:**
```json
{
  "status": "ok"
}
```

This only confirms the checkpoint itself succeeded (gob append) — it
doesn't reflect what Caraka Cloud said, since the push outcome is logged,
not surfaced to the caller (see `Counter.Checkpoint`). Check the `serve`
terminal's log right after:

- **If Caraka Cloud accepted it**, two lines — `PushConn.Push` logs the
  outgoing payload right before writing it, then `Counter.Checkpoint`
  logs the result:
  ```
  checkpoint push (tcp): sending to dev.caraka.cloud:9280: payload_bytes=<n> payload=<base64>
  checkpoint: tcp push succeeded, response: <line>
  ```
- **If Caraka Cloud rejected it or is unreachable:**
  ```
  checkpoint: tcp push failed, will retry next checkpoint: checkpoint push (tcp): dial dev.caraka.cloud:9280: <error> (response so far: "")
  ```
  (or a "write"/"read response" error instead of "dial" if the connection
  opened but something went wrong mid-exchange — in that case "response
  so far" may be non-empty, see `PushConn.Push`'s doc comment). Note
  whatever response line Caraka Cloud actually sends back here — that's
  the real signal this test exists to capture. If the connection drops
  right after the payload, confirm the receiving side is actually reading
  the framing correctly: loop reading a 4-byte big-endian length prefix,
  then that many bytes decoded with a *fresh* `encoding/gob` decoder into
  one `billing.CheckpointEntry` (`Timestamp int64, NodeID int32, Records
  []EgressRecord{UserID, BytesEgress, Assignments []AssignmentEgress{
  PublicIP, PublicPort}}`) — repeat until the connection is done — then
  write a single newline-terminated response line back. It's *not* one
  bare gob stream decodable with a single long-lived decoder; see
  `CheckpointLog`'s doc comment in `internal/billing/checkpoint.go` for
  why (each entry is independently framed because the log file can
  contain output from multiple separate `serve` process lifetimes). Note
  also that the payload is sent as-is, unencrypted — an earlier AES
  scheme keyed off `POST /session` was tried here and deliberately
  removed, see `PushConn.Push`'s doc comment.

---

## Test C: Confirm the counter reset is unconditional, and the file behaves as an outbox

```bash
curl -H "X-Session-Id: $SID" http://192.168.8.90:8080/api/v1/billing
```

**Expected result — still shows the totals from the snapshot Test B just
took** (the in-memory ledger isn't cleared by a checkpoint, only the kernel
counter is — see the "subtlety" note at the top of this file):
```json
[
  {"user_id": 101, "bytes_egress": 1284}
]
```

Trigger one more checkpoint *without* generating any new traffic first, to
see the ledger catch up to the reset kernel counter on the next collect:

```bash
curl -X POST http://192.168.8.90:8080/api/v1/billing/checkpoint \
  -H "X-Session-Id: $SID"

curl -H "X-Session-Id: $SID" http://192.168.8.90:8080/api/v1/billing
```

**Expected result — now reads back 0** (this collect ran after the
previous checkpoint's `nftx.ResetAllCounters`, and no new traffic came in
between):
```json
[
  {"user_id": 101, "bytes_egress": 0}
]
```

```bash
ls -la /mnt/nvme/billing/checkpoint.gob
```

**Expected result depends on what Test B's log showed:**

- **Push succeeded** — the file is back near-empty (`Counter.Checkpoint`
  calls `ckLog.Clear()` right after a successful push): those entries are
  Caraka Cloud's problem now, nothing left to keep locally.
- **Push failed** (saw a `checkpoint: tcp push failed, will retry next
  checkpoint` log line in Test B) — the file **grew** and was **not**
  cleared. The entries are still sitting there, waiting to be retried — see
  Test D.

---

## Test D: Confirm a failed push retries with the backlog on the next tick

Only meaningful if Test B/C just left you with a non-empty
`checkpoint.gob` (a failed push). If Test B succeeded, you can still
exercise this by pointing `--checkpoint-tcp-addr` at something that'll
fail first — e.g. restart `serve` with a wrong port temporarily, generate
traffic, checkpoint twice (both fail, two entries pile up in the file),
then restart again with the real address and checkpoint once more.

```bash
curl http://192.168.8.93/ -o /dev/null
curl -X POST http://192.168.8.90:8080/api/v1/billing/checkpoint \
  -H "X-Session-Id: $SID"
```

**Expected result, in Caraka Cloud's own logs:** the gob payload sent this
time decodes to **more than one `CheckpointEntry`** if the earlier failed
entries are still pending — the raw bytes are just whatever
`checkpoint.gob` currently holds (see `CheckpointLog.ReadBytes`), so a
backlog of N un-pushed ticks means N entries in one TCP write, not just the
latest tick's. This confirms the retry bundles the whole backlog into one
push rather than sending only the latest tick.

```bash
ls -la /mnt/nvme/billing/checkpoint.gob
```

**Expected result:** back near-empty again once this push succeeds — the
whole backlog (not just this tick's entry) got cleared together.

---

## Test E: Disable pushing entirely

Restart `serve` with an empty `--checkpoint-tcp-addr`:

```bash
sudo PURWABAYA_SESSION_AUTH=0 ./purwabaya serve --checkpoint-interval 15s --checkpoint-tcp-addr ""
```

Generate traffic, then checkpoint:

```bash
curl http://192.168.8.93/ -o /dev/null
curl -X POST http://192.168.8.90:8080/api/v1/billing/checkpoint \
  -H "X-Session-Id: $SID"
```

**Expected result:** `{"status":"ok"}`, no attempt to reach Caraka Cloud at
all (nothing in the log about a tcp push — `push` is `nil` when
`--checkpoint-tcp-addr` is empty, see `cmdServe` and `Counter.Checkpoint`).
But **`checkpoint.gob` now just keeps growing forever**, tick after tick — with
pushing disabled there's no success event to ever trigger `ckLog.Clear()`,
so this is the one mode where the file goes back to being an unbounded,
never-cleared history log rather than a small outbox. Worth knowing if you
leave `--checkpoint-tcp-addr ""` set for a long-running server.

---

## Cleanup

```bash
curl -X POST http://192.168.8.90:8080/api/v1/deassign \
  -H "X-Session-Id: $SID" \
  -H "Content-Type: application/json" \
  -d '{"sequence":1}'

sudo rm -f /mnt/nvme/billing/checkpoint.gob
```

---

## Summary

| Test | What it checks |
|---|---|
| A | Real egress accumulates in the ledger before the push test is meaningful |
| B | `POST /billing/checkpoint` pushes to the real dev Caraka Cloud TCP endpoint — records what it actually responds with |
| C | The kernel egress counter reset is unconditional (always happens) but the in-memory ledger only catches up to it on the *next* collect; the checkpoint file is cleared on a successful push, left alone on a failed one |
| D | A failed push's entries stay in the file and get retried, bundled with the next tick's entry, in one TCP write — until a push finally succeeds and clears the whole backlog at once |
| E | `--checkpoint-tcp-addr ""` disables pushing entirely — counters still reset every tick, but the file is never cleared and grows unbounded |
