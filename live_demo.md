# Live Demo — purwabaya walkthrough

Narrated, step-by-step walkthrough of every purwabaya function, including the
billing/egress-accounting feature (user_id, sequence, per-assignment named
egress counters, `GET /billing`, checkpoint persistence). Meant to be read
from and commands pasted one at a time during a live demo — for an
automated pass/fail version, see `scripts/smoke_test.sh`; for a
self-running narrated script, see `scripts/live_demo.sh`.

Variables used throughout (substitute your own, or export them):

```bash
export PORT=8080
export IP_BLOCK=203.0.113.220     LOCAL_BLOCK=10.66.6.220     USER_BLOCK=4201
export IP_PASSTHRU=203.0.113.221  LOCAL_PASSTHRU=10.66.6.221  USER_PASSTHRU=4202
export IP_PORT=203.0.113.222      LOCAL_PORT_IP=10.66.6.222
export USER_PORT_A=4203 USER_PORT_B=4204
```

---

## 1. Build + clean slate

```bash
make build
sudo nft delete table ip purwabaya_nat 2>/dev/null
sudo nft delete table ip purwabaya_filter 2>/dev/null
sudo mkdir -p /mnt/nvme/billing
```

> Not actually required — `OpenCheckpointLog` creates the directory
> automatically if it's missing — but doing it upfront means the very
> first checkpoint write doesn't have to.

---

## 2. Start server

Short intervals so the demo doesn't need to wait long:

Session auth is on by default now; this demo walks through the simpler
presence-only flow, so it's disabled here with `PURWABAYA_SESSION_AUTH=0`:

```bash
sudo PURWABAYA_SESSION_AUTH=0 ./purwabaya serve --addr ":$PORT" --counter-interval 3s \
  --checkpoint-path /mnt/nvme/billing/checkpoint-demo.gob --checkpoint-interval 5s
```

**Expected:**
```
<date> <time> counter collector started (interval=3s, output=/var/log/purwabaya/counters.json)
<date> <time> purwabaya HTTP API listening on :8080 (replication mode=eventual, peers=[])
```

---

## 3. Create a session

With session auth disabled (as started above), `X-Session-Id` is
presence-only (FR-18/§9) — no identity behind it, just an audit-trail
marker.

```bash
curl -sS -X POST "http://localhost:$PORT/api/v1/session"
```

**Expected:**
```json
{"session_id": "sess-..."}
```

```bash
export SID="<paste session_id here>"
```

---

## 4. assign-host-block — whole IP, default-block

```bash
curl -sS -X POST "http://localhost:$PORT/api/v1/assign/host-block" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_BLOCK\",\"local_ip\":\"$LOCAL_BLOCK\",\"user_id\":$USER_BLOCK}"
```

**Expected:**
```json
{"sequence": 1}
```

```bash
export SEQ_BLOCK=1   # substitute the real value
```

---

## 5. assign-host-passthru — whole IP, default-open

```bash
curl -sS -X POST "http://localhost:$PORT/api/v1/assign/host-passthru" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_PASSTHRU\",\"local_ip\":\"$LOCAL_PASSTHRU\",\"user_id\":$USER_PASSTHRU}"
```

**Expected:**
```json
{"sequence": 2}
```

---

## 6. assign-port — one public_ip:port shared by two different users

Same public IP, two different ports, two different `user_id`s — this is the
case the billing rework's per-assignment egress counter exists to
disambiguate.

```bash
curl -sS -X POST "http://localhost:$PORT/api/v1/assign/port" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_PORT\",\"public_port\":8080,\"local_ip\":\"$LOCAL_PORT_IP\",\"local_port\":80,\"proto\":\"tcp\",\"user_id\":$USER_PORT_A}"

curl -sS -X POST "http://localhost:$PORT/api/v1/assign/port" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_PORT\",\"public_port\":9090,\"local_ip\":\"$LOCAL_PORT_IP\",\"local_port\":90,\"proto\":\"tcp\",\"user_id\":$USER_PORT_B}"
```

**Expected (two calls, two sequences):**
```json
{"sequence": 3}
{"sequence": 4}
```

```bash
export SEQ_PORT_A=3 SEQ_PORT_B=4   # substitute real values
```

---

## 7. GET /assigned — everything currently managed

```bash
curl -sS -H "X-Session-Id: $SID" "http://localhost:$PORT/api/v1/assigned"
```

**Expected:** array of 3 public IPs (`$IP_BLOCK` mode `host_block`,
`$IP_PASSTHRU` mode `host_passthru`, `$IP_PORT` mode `port` with 2
assignments), each assignment carrying its `user_id`.

---

## 8. dry-run — preview without touching the live ruleset

```bash
curl -sS -X POST "http://localhost:$PORT/api/v1/firewall/whitelist" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_BLOCK\",\"source_ip\":\"198.51.100.50\",\"dry_run\":true}"
```

**Expected:**
```json
{"id": 5, "dry_run": true, "dry_run_path": "/tmp/purwabaya-dryrun-....conf"}
```

```bash
cat /tmp/purwabaya-dryrun-....conf   # the small add/insert script this whitelist would run, as a commented preview
sudo nft list table ip purwabaya_filter | grep 198.51.100.50   # expect: no match
```

---

## 9. whitelist / blacklist for real

```bash
curl -sS -X POST "http://localhost:$PORT/api/v1/firewall/whitelist" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_BLOCK\",\"source_ip\":\"198.51.100.50\",\"port\":22}"

curl -sS -X POST "http://localhost:$PORT/api/v1/firewall/blacklist" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_PASSTHRU\",\"source_ip\":\"192.0.2.99\"}"
```

**Expected:** both return `{"id": N}` — whitelist opens SSH from
198.51.100.50 on the block-default IP; blacklist narrows the
default-open passthru IP against 192.0.2.99.

---

## 10. GET /firewall — ACL entries for one IP

```bash
curl -sS -H "X-Session-Id: $SID" "http://localhost:$PORT/api/v1/firewall?public_ip=$IP_BLOCK"
```

**Expected:** array with the whitelist entry from step 9.

---

## 11. rate-limit + logging

```bash
curl -sS -X POST "http://localhost:$PORT/api/v1/rate-limit" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_BLOCK\",\"rate\":1000,\"burst\":200}"

curl -sS -X POST "http://localhost:$PORT/api/v1/logging" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_BLOCK\",\"enabled\":true}"
```

**Expected (both):** `{"status": "ok"}`

---

## 12. nftables walkthrough — what all of the above actually rendered

```bash
# DNAT/SNAT for $IP_BLOCK — note uid=<USER_BLOCK> in the comment
sudo nft list table ip purwabaya_nat | grep "$IP_BLOCK"

# ACL + rate-limit rules for $IP_BLOCK in the inbound chain
sudo nft list chain ip purwabaya_filter inbound

# existing per-IP ingress packet/byte counter
sudo nft list table ip purwabaya_filter | grep "cnt;ip=$IP_BLOCK"

# billing feature: dedicated named egress counter + outbound chain rule
sudo nft list counter ip purwabaya_filter "egress_${SEQ_BLOCK}"
sudo nft list chain ip purwabaya_filter outbound
```

**Expected:** the DNAT rule's comment shows `id=...;ty=hb;pr=-;uid=4201`; the
`outbound` chain (postrouting, priority 50 — before SNAT's 100) has one rule
per assignment referencing its own `egress_<sequence>` counter object.

---

## 13. (best-effort) generate real egress traffic

Environment-dependent — if this doesn't produce real routable traffic on
your box, the counter just stays at 0, which is still fine to talk through.

```bash
sudo ip addr add "$LOCAL_PORT_IP/32" dev lo
curl -sS --interface "$LOCAL_PORT_IP" --max-time 2 http://example.com -o /dev/null
sudo nft list counter ip purwabaya_filter "egress_${SEQ_PORT_A}"
```

**Expected:** `packets`/`bytes` non-zero if the request actually routed;
otherwise still 0 (harmless for the rest of the demo).

---

## 14. GET /billing — per-user egress totals

`GET /billing` reads from the in-memory ledger, which only gets populated
once a checkpoint tick (`--checkpoint-interval`, 5s above) has collected
at least once — force one on demand instead of waiting:

```bash
curl -sS -X POST -H "X-Session-Id: $SID" "http://localhost:$PORT/api/v1/billing/checkpoint"
curl -sS -H "X-Session-Id: $SID" "http://localhost:$PORT/api/v1/billing"
curl -sS -H "X-Session-Id: $SID" "http://localhost:$PORT/api/v1/billing?user_id=$USER_PORT_A"
```

**Expected:** array of `{"user_id": N, "bytes_egress": N}`, sorted by
user_id; the filtered call returns just `$USER_PORT_A`'s entry.

---

## 15. deassign — unknown sequence rejected before Manager runs

```bash
curl -sS -X POST "http://localhost:$PORT/api/v1/deassign" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d '{"sequence":999999}'
```

**Expected:**
```json
{"error": "sequence 999999 not found", "code": "ERR_NOT_FOUND"}
```

> This 404s at the `RuleMapping` existence check — `Manager.Deassign` never
> runs at all for a sequence that was never assigned (or already consumed).

---

## 16. deassign one port — no cascade, sibling port survives

```bash
curl -sS -X POST "http://localhost:$PORT/api/v1/deassign" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"sequence\":$SEQ_PORT_A}"
```

**Expected:** `{"status": "ok", "cascaded": false}`

```bash
sudo nft list table ip purwabaya_filter | grep "egress_${SEQ_PORT_A}"   # expect: no match (cleaned up)
sudo nft list table ip purwabaya_nat | grep "$IP_PORT"                  # expect: match (port B's assignment survives)
```

---

## 17. deassign the last assignment on an IP — full cascade

```bash
curl -sS -X POST "http://localhost:$PORT/api/v1/deassign" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"sequence\":$SEQ_PORT_B}"
```

**Expected:** `{"status": "ok", "cascaded": true}`

```bash
sudo nft list table ip purwabaya_nat | grep "$IP_PORT"   # expect: no match, fully torn down
```

---

## 18. Billing checkpoint persisted to disk

```bash
sleep 6   # let the 5s checkpoint loop fire at least once
ls -la /mnt/nvme/billing/checkpoint-demo.gob
```

**Expected:** file exists, non-zero size (binary gob — internal format, not
meant to be read directly).

---

## Cleanup

```bash
sudo pkill -f "purwabaya serve"
sudo nft delete table ip purwabaya_nat 2>/dev/null
sudo nft delete table ip purwabaya_filter 2>/dev/null
sudo ip addr del "$LOCAL_PORT_IP/32" dev lo 2>/dev/null
sudo rm -f /mnt/nvme/billing/checkpoint-demo.gob
```
