#!/usr/bin/env bash
# Self-running, narrated companion to live_demo.md — same 18 steps, same
# endpoints, same expected results, but auto-extracts session_id/sequence
# values instead of asking you to paste them, and pauses between steps so
# a presenter can talk before each one runs. Meant to be screen-recorded.
#
# Interactive by default: press Enter to run each step, see its real
# output, then Enter again to continue. Pass --auto for an unattended
# pass with a fixed delay instead (DEMO_DELAY seconds, default 2).
#
# Must run as root (CAP_NET_ADMIN for nft). Needs python3 (already a repo
# dependency, see test/docker/backend/Dockerfile) to pull fields out of
# JSON responses.

set -euo pipefail

if [[ $EUID -ne 0 ]]; then
  echo "must run as root (sudo $0)" >&2
  exit 1
fi

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

AUTO=0
[[ "${1:-}" == "--auto" ]] && AUTO=1
DEMO_DELAY="${DEMO_DELAY:-2}"

PORT="${PORT:-8080}"
BILLING_DIR="${BILLING_DIR:-/tmp/purwabaya-demo-billing}"
CHECKPOINT_PATH="$BILLING_DIR/checkpoint-demo.gob"

IP_BLOCK="${IP_BLOCK:-203.0.113.220}";     LOCAL_BLOCK="${LOCAL_BLOCK:-10.66.6.220}";     USER_BLOCK="${USER_BLOCK:-4201}"
IP_PASSTHRU="${IP_PASSTHRU:-203.0.113.221}"; LOCAL_PASSTHRU="${LOCAL_PASSTHRU:-10.66.6.221}"; USER_PASSTHRU="${USER_PASSTHRU:-4202}"
IP_PORT="${IP_PORT:-203.0.113.222}";       LOCAL_PORT_IP="${LOCAL_PORT_IP:-10.66.6.222}"
USER_PORT_A="${USER_PORT_A:-4203}"; USER_PORT_B="${USER_PORT_B:-4204}"

SID=""
SEQ_BLOCK=""; SEQ_PORT_A=""; SEQ_PORT_B=""
SERVER_PID=""

json_field() { python3 -c "import json,sys;print(json.load(sys.stdin)$1)"; }

banner() {
  echo
  echo "================================================================"
  echo "  $1"
  echo "================================================================"
  [[ -n "${2:-}" ]] && echo "$2"
}

# Pauses for narration (Enter) or, in --auto mode, sleeps DEMO_DELAY
# seconds instead — either way this is the beat before a step's commands
# actually run, so a presenter has time to explain what's about to happen.
beat() {
  if [[ "$AUTO" == "1" ]]; then
    sleep "$DEMO_DELAY"
  else
    read -r -p "-- press Enter to run this step -- "
  fi
}

# Echoes cmd like a shell prompt (readable on a recording), then runs it
# and prints its output.
run() {
  echo "\$ $*"
  "$@"
}

curl_api() {
  curl -sS "$@"
  echo
}

cleanup() {
  echo
  echo "[demo] cleaning up"
  [[ -n "$SERVER_PID" ]] && kill "$SERVER_PID" 2>/dev/null || true
  sleep 0.3
  nft delete table ip purwabaya_nat 2>/dev/null || true
  nft delete table ip purwabaya_filter 2>/dev/null || true
  ip addr del "$LOCAL_PORT_IP/32" dev lo 2>/dev/null || true
  rm -f "$CHECKPOINT_PATH"
}
trap cleanup EXIT

banner "purwabaya live demo" "public-IP NAT + per-public-IP firewall gateway — full walkthrough incl. billing/egress accounting"
beat

banner "1. Build + clean slate"
run make build
nft delete table ip purwabaya_nat 2>/dev/null || true
nft delete table ip purwabaya_filter 2>/dev/null || true
mkdir -p "$BILLING_DIR"
beat

banner "2. Start server" "session auth disabled for this demo (PURWABAYA_SESSION_AUTH=0) — presence-only X-Session-Id, matching the simpler flow"
PURWABAYA_SESSION_AUTH=0 ./purwabaya serve --addr ":$PORT" --counter-interval 3s \
  --checkpoint-path "$CHECKPOINT_PATH" --checkpoint-interval 5s &
SERVER_PID=$!
sleep 1
echo "[demo] server pid=$SERVER_PID"
beat

banner "3. Create a session" "X-Session-Id is presence-only here — no identity behind it, just an audit-trail marker"
SESSION_JSON=$(run curl -sS -X POST "http://localhost:$PORT/api/v1/session")
echo "$SESSION_JSON"
SID=$(echo "$SESSION_JSON" | json_field "['session_id']")
echo "[demo] SID=$SID"
beat

banner "4. assign-host-block — whole IP, default-block"
RESP=$(run curl -sS -X POST "http://localhost:$PORT/api/v1/assign/host-block" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_BLOCK\",\"local_ip\":\"$LOCAL_BLOCK\",\"user_id\":$USER_BLOCK}")
echo "$RESP"
SEQ_BLOCK=$(echo "$RESP" | json_field "['sequence']")
beat

banner "5. assign-host-passthru — whole IP, default-open"
curl_api -X POST "http://localhost:$PORT/api/v1/assign/host-passthru" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_PASSTHRU\",\"local_ip\":\"$LOCAL_PASSTHRU\",\"user_id\":$USER_PASSTHRU}"
beat

banner "6. assign-port — one public_ip:port shared by two different users" \
  "same public IP, two ports, two user_ids — this is what the per-assignment egress counter disambiguates"
RESP_A=$(curl -sS -X POST "http://localhost:$PORT/api/v1/assign/port" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_PORT\",\"public_port\":8080,\"local_ip\":\"$LOCAL_PORT_IP\",\"local_port\":80,\"proto\":\"tcp\",\"user_id\":$USER_PORT_A}")
echo "$RESP_A"
SEQ_PORT_A=$(echo "$RESP_A" | json_field "['sequence']")
RESP_B=$(curl -sS -X POST "http://localhost:$PORT/api/v1/assign/port" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_PORT\",\"public_port\":9090,\"local_ip\":\"$LOCAL_PORT_IP\",\"local_port\":90,\"proto\":\"tcp\",\"user_id\":$USER_PORT_B}")
echo "$RESP_B"
SEQ_PORT_B=$(echo "$RESP_B" | json_field "['sequence']")
beat

banner "7. GET /assigned — everything currently managed"
curl_api -H "X-Session-Id: $SID" "http://localhost:$PORT/api/v1/assigned"
beat

banner "8. dry-run — preview without touching the live ruleset"
DRYRUN_JSON=$(run curl -sS -X POST "http://localhost:$PORT/api/v1/firewall/whitelist" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_BLOCK\",\"source_ip\":\"198.51.100.50\",\"dry_run\":true}")
echo "$DRYRUN_JSON"
DRYRUN_PATH=$(echo "$DRYRUN_JSON" | json_field "['dry_run_path']")
cat "$DRYRUN_PATH"
nft list table ip purwabaya_filter | grep 198.51.100.50 || echo "(no match, as expected — dry-run only)"
beat

banner "9. whitelist / blacklist for real"
curl_api -X POST "http://localhost:$PORT/api/v1/firewall/whitelist" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_BLOCK\",\"source_ip\":\"198.51.100.50\",\"port\":22}"
curl_api -X POST "http://localhost:$PORT/api/v1/firewall/blacklist" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_PASSTHRU\",\"source_ip\":\"192.0.2.99\"}"
beat

banner "10. GET /firewall — ACL entries for one IP"
curl_api -H "X-Session-Id: $SID" "http://localhost:$PORT/api/v1/firewall?public_ip=$IP_BLOCK"
beat

banner "11. rate-limit + logging"
curl_api -X POST "http://localhost:$PORT/api/v1/rate-limit" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_BLOCK\",\"rate\":1000,\"burst\":200}"
curl_api -X POST "http://localhost:$PORT/api/v1/logging" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"public_ip\":\"$IP_BLOCK\",\"enabled\":true}"
beat

banner "12. nftables walkthrough — what all of the above actually rendered"
run nft list table ip purwabaya_nat | grep "$IP_BLOCK" || true
echo
run nft list chain ip purwabaya_filter inbound
echo
run nft list table ip purwabaya_filter | grep "cnt;ip=$IP_BLOCK" || true
echo
run nft list counter ip purwabaya_filter "egress_${SEQ_BLOCK}" || true
echo
run nft list chain ip purwabaya_filter outbound
beat

banner "13. (best-effort) generate real egress traffic" \
  "environment-dependent — if this doesn't route, the counter just stays 0, still fine to talk through"
ip addr add "$LOCAL_PORT_IP/32" dev lo 2>/dev/null || true
curl -sS --interface "$LOCAL_PORT_IP" --max-time 2 http://example.com -o /dev/null || true
run nft list counter ip purwabaya_filter "egress_${SEQ_PORT_A}"
beat

banner "14. GET /billing — per-user egress totals" \
  "in-memory ledger, only populated once a checkpoint tick has collected at least once — forcing one on demand"
curl_api -X POST -H "X-Session-Id: $SID" "http://localhost:$PORT/api/v1/billing/checkpoint"
curl_api -H "X-Session-Id: $SID" "http://localhost:$PORT/api/v1/billing"
curl_api -H "X-Session-Id: $SID" "http://localhost:$PORT/api/v1/billing?user_id=$USER_PORT_A"
beat

banner "15. deassign — unknown sequence rejected before Manager runs"
curl_api -X POST "http://localhost:$PORT/api/v1/deassign" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d '{"sequence":999999}'
beat

banner "16. deassign one port — no cascade, sibling port survives"
curl_api -X POST "http://localhost:$PORT/api/v1/deassign" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"sequence\":$SEQ_PORT_A}"
nft list table ip purwabaya_filter | grep "egress_${SEQ_PORT_A}" && echo "(unexpected match)" || echo "(no match, cleaned up as expected)"
nft list table ip purwabaya_nat | grep "$IP_PORT" || true
beat

banner "17. deassign the last assignment on an IP — full cascade"
curl_api -X POST "http://localhost:$PORT/api/v1/deassign" \
  -H "X-Session-Id: $SID" -H 'Content-Type: application/json' \
  -d "{\"sequence\":$SEQ_PORT_B}"
nft list table ip purwabaya_nat | grep "$IP_PORT" && echo "(unexpected match)" || echo "(no match, fully torn down as expected)"
beat

banner "18. Billing checkpoint persisted to disk"
sleep 6
run ls -la "$CHECKPOINT_PATH"
beat

banner "Demo complete" "tearing down (server, nftables tables, loopback address, checkpoint file)"
