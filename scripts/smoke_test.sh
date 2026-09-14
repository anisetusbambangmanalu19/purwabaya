#!/usr/bin/env bash
# End-to-end acceptance test for purwabaya (brief §11 step 14).
#
# Part A drives the CLI directly against the host's real nftables state:
# assign / whitelist / port assign / partial cascade / full cascade.
#
# Part B drives the HTTP API across two genuinely independent nodes. Since
# nf_tables state is per network-namespace, "two local instances" only
# means something if each has its own netns — otherwise they'd fight over
# the same kernel tables. This script creates ns-primary/ns-replica, wires
# a veth pair between them, runs `purwabaya serve` in each, and confirms a
# mutation made on the primary shows up on the replica with the same ID.
#
# Must run as root (CAP_NET_ADMIN for nft, netns creation, port binds).

set -euo pipefail

if [[ $EUID -ne 0 ]]; then
  echo "must run as root (sudo $0)" >&2
  exit 1
fi

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="$ROOT_DIR/.smoke-purwabaya"
NS_PRIMARY="purwabaya-smoke-primary"
NS_REPLICA="purwabaya-smoke-replica"
VETH_PRIMARY="veth-nfp"
VETH_REPLICA="veth-nfr"
IP_PRIMARY="10.250.0.1"
IP_REPLICA="10.250.0.2"
PORT=8080

PRIMARY_PID=""
REPLICA_PID=""

log() { echo "[smoke] $*" >&2; }

cleanup() {
  log "cleaning up"
  [[ -n "$PRIMARY_PID" ]] && kill "$PRIMARY_PID" 2>/dev/null || true
  [[ -n "$REPLICA_PID" ]] && kill "$REPLICA_PID" 2>/dev/null || true
  sleep 0.3
  ip netns exec "$NS_PRIMARY" nft delete table ip purwabaya_nat 2>/dev/null || true
  ip netns exec "$NS_PRIMARY" nft delete table ip purwabaya_filter 2>/dev/null || true
  ip netns exec "$NS_REPLICA" nft delete table ip purwabaya_nat 2>/dev/null || true
  ip netns exec "$NS_REPLICA" nft delete table ip purwabaya_filter 2>/dev/null || true
  ip netns del "$NS_PRIMARY" 2>/dev/null || true
  ip netns del "$NS_REPLICA" 2>/dev/null || true
  nft delete table ip purwabaya_nat 2>/dev/null || true
  nft delete table ip purwabaya_filter 2>/dev/null || true
  rm -f "$BIN"
}
trap cleanup EXIT

pass() { echo "  OK: $*"; }
fail() { echo "  FAIL: $*" >&2; exit 1; }

log "building purwabaya"
( cd "$ROOT_DIR" && GOWORK=off go build -o "$BIN" ./cmd/purwabaya )

# ============================================================
# Part A: CLI flow against the host's own nftables state
# ============================================================
echo "=== Part A: CLI flow ==="

nft delete table ip purwabaya_nat 2>/dev/null || true
nft delete table ip purwabaya_filter 2>/dev/null || true

IP_A=203.0.113.211
IP_B=203.0.113.212

ID_HOST=$("$BIN" assign-host-block --public-ip "$IP_A" --local-ip 10.0.0.211 | python3 -c "import json,sys;print(json.load(sys.stdin)['id'])")
pass "assign-host-block -> $ID_HOST"

DRYRUN_OUT=$("$BIN" whitelist --public-ip "$IP_A" --source-ip 198.51.100.99 --dry-run)
echo "$DRYRUN_OUT" | python3 -c "
import json, sys
d = json.load(sys.stdin)
assert d.get('dry_run') is True, d
assert d.get('dry_run_path'), d
"
DRYRUN_PATH=$(echo "$DRYRUN_OUT" | python3 -c "import json,sys;print(json.load(sys.stdin)['dry_run_path'])")
grep -q "198.51.100.99" "$DRYRUN_PATH" || fail "dry-run .conf missing the expected rule"
nft list table ip purwabaya_filter | grep -q "198.51.100.99" && fail "dry-run must NOT touch the live ruleset"
rm -f "$DRYRUN_PATH"
pass "whitelist --dry-run: wrote+checked temp .conf, did not apply"

WL_ID=$("$BIN" whitelist --public-ip "$IP_A" --source-ip 198.51.100.20 | python3 -c "import json,sys;print(json.load(sys.stdin)['id'])")
pass "whitelist -> $WL_ID"

FW_COUNT=$("$BIN" firewall-list --public-ip "$IP_A" | python3 -c "import json,sys;print(len(json.load(sys.stdin)))")
[[ "$FW_COUNT" == "1" ]] || fail "expected 1 firewall entry for $IP_A, got $FW_COUNT"
pass "firewall-list shows 1 entry"

PORT_ID_1=$("$BIN" assign-port --public-ip "$IP_B" --public-port 8080 --local-ip 10.0.0.212 --local-port 80 --proto tcp | python3 -c "import json,sys;print(json.load(sys.stdin)['id'])")
pass "assign-port 8080 -> $PORT_ID_1"

PORT_ID_2=$("$BIN" assign-port --public-ip "$IP_B" --public-port 9090 --local-ip 10.0.0.212 --local-port 90 --proto tcp | python3 -c "import json,sys;print(json.load(sys.stdin)['id'])")
pass "assign-port 9090 -> $PORT_ID_2"

CASCADED_1=$("$BIN" deassign --id "$PORT_ID_1" | python3 -c "import json,sys;print(json.load(sys.stdin)['cascaded'])")
[[ "$CASCADED_1" == "False" ]] || fail "deassigning one of two ports should not cascade, got cascaded=$CASCADED_1"
pass "deassign port 8080: no cascade (port 9090 survives)"

nft list table ip purwabaya_filter | grep -q "9090" || fail "surviving port 9090 rule missing from ruleset"
pass "confirmed via nft list ruleset: port 9090 rule still present"

CASCADED_2=$("$BIN" deassign --id "$PORT_ID_2" | python3 -c "import json,sys;print(json.load(sys.stdin)['cascaded'])")
[[ "$CASCADED_2" == "True" ]] || fail "deassigning the last port should cascade, got cascaded=$CASCADED_2"
pass "deassign port 9090: cascade (last assignment on $IP_B)"

nft list table ip purwabaya_filter | grep -q "$IP_B" && fail "$IP_B should be fully gone after cascade"
pass "confirmed: $IP_B fully gone from ruleset"

CASCADED_H=$("$BIN" deassign --id "$ID_HOST" | python3 -c "import json,sys;print(json.load(sys.stdin)['cascaded'])")
[[ "$CASCADED_H" == "True" ]] || fail "host-type deassign should always cascade"
pass "deassign host-block: cascade"

REMAINING=$("$BIN" assigned | python3 -c "import json,sys;print(len(json.load(sys.stdin)))")
[[ "$REMAINING" == "0" ]] || fail "expected 0 assigned IPs after full teardown, got $REMAINING"
pass "assigned IPs list is empty — full teardown confirmed"

# ============================================================
# Part B: HTTP API across two independent nodes (netns + veth)
# ============================================================
echo "=== Part B: HTTP primary/replica replication ==="

ip netns add "$NS_PRIMARY"
ip netns add "$NS_REPLICA"
ip link add "$VETH_PRIMARY" type veth peer name "$VETH_REPLICA"
ip link set "$VETH_PRIMARY" netns "$NS_PRIMARY"
ip link set "$VETH_REPLICA" netns "$NS_REPLICA"

ip netns exec "$NS_PRIMARY" ip addr add "$IP_PRIMARY/30" dev "$VETH_PRIMARY"
ip netns exec "$NS_PRIMARY" ip link set "$VETH_PRIMARY" up
ip netns exec "$NS_PRIMARY" ip link set lo up

ip netns exec "$NS_REPLICA" ip addr add "$IP_REPLICA/30" dev "$VETH_REPLICA"
ip netns exec "$NS_REPLICA" ip link set "$VETH_REPLICA" up
ip netns exec "$NS_REPLICA" ip link set lo up

pass "netns + veth pair up ($IP_PRIMARY <-> $IP_REPLICA)"

ip netns exec "$NS_REPLICA" env PURWABAYA_SESSION_AUTH=0 "$BIN" serve --addr "0.0.0.0:$PORT" --node-id 2 \
  > /tmp/purwabaya-smoke-replica.log 2>&1 &
REPLICA_PID=$!

ip netns exec "$NS_PRIMARY" env PURWABAYA_SESSION_AUTH=0 "$BIN" serve --addr "0.0.0.0:$PORT" \
  --replicas "http://$IP_REPLICA:$PORT" --mode eventual --node-id 1 \
  > /tmp/purwabaya-smoke-primary.log 2>&1 &
PRIMARY_PID=$!

sleep 1

curl_p() { ip netns exec "$NS_PRIMARY" curl -sS --max-time 5 "$@"; }
curl_r() { ip netns exec "$NS_REPLICA" curl -sS --max-time 5 "$@"; }

SID=$(curl_p -X POST "http://$IP_PRIMARY:$PORT/api/v1/session" | python3 -c "import json,sys;print(json.load(sys.stdin)['session_id'])")
pass "minted session on primary: $SID"

RESP=$(curl_p -X POST "http://$IP_PRIMARY:$PORT/api/v1/assign/host-block" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d '{"public_ip":"203.0.113.220","local_ip":"10.0.0.220"}')
PRIMARY_ID=$(echo "$RESP" | python3 -c "import json,sys;print(json.load(sys.stdin)['id'])")
pass "assigned 203.0.113.220 on primary -> id=$PRIMARY_ID"

# eventual replication is async; give it a moment
sleep 1

REPLICA_STATE=$(curl_r "http://$IP_REPLICA:$PORT/api/v1/assigned" -H "X-Session-Id: $SID")
echo "$REPLICA_STATE" | python3 -c "
import json, sys
data = json.load(sys.stdin)
assert len(data) == 1, f'expected 1 assigned IP on replica, got {len(data)}: {data}'
assert data[0]['public_ip'] == '203.0.113.220', data
assert data[0]['assignments'][0]['id'] == int('$PRIMARY_ID'), data
print('ok')
"
pass "replica has matching assignment with IDENTICAL id ($PRIMARY_ID)"

# loop-prevention check: replica's own ruleset must not have re-forwarded
# anything back to a (nonexistent) further peer — nothing to assert via
# HTTP here beyond the fact the replica didn't need a --replicas flag at
# all, but confirm the replica's log shows no outbound forward attempts.
if grep -qi "X-Replicated-From" /tmp/purwabaya-smoke-replica.log 2>/dev/null; then
  fail "replica should not attempt to forward further"
fi
pass "no replication loop"

echo
echo "=== ALL SMOKE TESTS PASSED ==="
