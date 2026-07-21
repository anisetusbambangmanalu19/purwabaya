#!/usr/bin/env bash
# End-to-end test: purwabaya as a real NAT/firewall gateway between a real
# LAN (via ipvlan, so the gateway gets a genuine 192.168.1.x address) and
# a "private" network that is unreachable from anywhere except through
# the gateway.
#
#   LAN  ---- public_net (ipvlan on wlp1s0) ---- [gateway: purwabaya]
#                                                    |
#                                           private_net (10.10.10.0/28, internal)
#                                                    |
#                                          backend-b (.11)   backend-c (.12)
#                                          (sshd + http, simulated real servers)
#
# ipvlan (not macvlan) because the parent is commonly WiFi: macvlan gives
# each container its own MAC, which most WiFi APs silently drop as
# unassociated; ipvlan shares the parent's MAC.
#
# A known ipvlan/macvlan limitation: the docker HOST itself can't talk to
# its own ipvlan children without a "shim" slave interface on the host
# (a real separate LAN machine has no such problem -- it just talks to
# 192.168.1.240 directly). This script sets up that shim purely so it can
# self-test from the docker host; it is not part of purwabaya or a real
# deployment.
#
# Requires: docker + docker compose v2, ssh + sshpass on the host (for the
# SSH-forwarding check), root (for the shim interface and container
# privileges -- docker does the privileged bits inside the gateway
# container via --cap-add NET_ADMIN).
#
# PARENT INTERFACE / SUBNET ARE HOST-SPECIFIC: see docker-compose.yml.
#
# Backend-b/backend-c's default route points at the gateway container
# (see backend/entrypoint.sh), not Docker's own bridge gateway -- exactly
# like a real backend server behind a real NAT gateway routes through it,
# not around it. Without that, replies would try to leave private_net
# directly via the host, which `internal: true` correctly refuses.

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_DIR"

DC="docker compose"
PARENT_IF="wlp1s0"
PUBLIC_IP="192.168.1.240"    # gateway, see docker-compose.yml
SHIM_IF="purwabaya-e2e-shim"
SHIM_IP="192.168.1.241"      # host-side-only, see header comment
B_IP="10.10.10.11"
C_IP="10.10.10.12"
SSH_USER="demo"
SSH_PASS="demo123"
SSH_OPTS=(-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=3 -b "$SHIM_IP")

log() { echo "[e2e] $*" >&2; }
pass() { echo "  OK: $*"; }
fail() { echo "  FAIL: $*" >&2; exit 1; }

cleanup() {
  log "tearing down"
  $DC down -v --remove-orphans >/dev/null 2>&1 || true
  ip link delete "$SHIM_IF" >/dev/null 2>&1 || true
}
trap cleanup EXIT

exec_purwabaya() { $DC exec -T gateway purwabaya "$@"; }
json_field() { python3 -c "import json,sys;print(json.load(sys.stdin)$1)"; }
ssh_check() { sshpass -p "$SSH_PASS" ssh "${SSH_OPTS[@]}" -p "$1" "$SSH_USER@$2" hostname 2>/dev/null; }
lan_curl() { curl --interface "$SHIM_IF" "$@"; }
# A real external client has no route to private_net at all. The docker
# HOST isn't that client -- as the ipvlan parent's owner it has its own
# quirks (hence the shim above) -- a throwaway container on public_net is
# the honest stand-in for "some caller out there", and is what requirement
# #3 is actually about.
public_client_curl() {
  docker run --rm --network purwabaya-e2e_public_net curlimages/curl:latest "$@"
}

if [[ $EUID -ne 0 ]]; then
  fail "must run as root (sudo $0) -- needed for the host-side ipvlan shim"
fi

log "setting up host-side ipvlan shim ($SHIM_IF, $SHIM_IP) to self-test from this docker host"
ip link add "$SHIM_IF" link "$PARENT_IF" type ipvlan mode l2
ip addr add "$SHIM_IP/24" dev "$SHIM_IF"
ip link set "$SHIM_IF" up

log "building + starting containers"
$DC up -d --build

log "waiting for gateway to become healthy"
status=""
for i in $(seq 1 30); do
  status=$($DC ps --format '{{.Health}}' gateway 2>/dev/null || true)
  [[ "$status" == "healthy" ]] && break
  sleep 1
done
[[ "$status" == "healthy" ]] || fail "gateway never became healthy"
pass "gateway container up, reachable at $PUBLIC_IP on the real LAN"

echo "=== 1/6: nothing reachable before any assignment ==="
lan_curl -s -o /dev/null --max-time 3 "http://$PUBLIC_IP:8081/" && fail "8081 should not be reachable before any assignment" || true
pass "no mapping yet -> 8081 unreachable, as expected"

echo "=== 2/6: forward gateway public IP:port -> backend-b/backend-c private IP:port (HTTP + SSH each) ==="
ID_B_HTTP=$(exec_purwabaya assign-port --public-ip "$PUBLIC_IP" --public-port 8081 --local-ip "$B_IP" --local-port 80 --proto tcp | json_field "['id']")
pass "assigned $PUBLIC_IP:8081 -> $B_IP:80 (id=$ID_B_HTTP)"
ID_C_HTTP=$(exec_purwabaya assign-port --public-ip "$PUBLIC_IP" --public-port 8082 --local-ip "$C_IP" --local-port 80 --proto tcp | json_field "['id']")
pass "assigned $PUBLIC_IP:8082 -> $C_IP:80 (id=$ID_C_HTTP)"
ID_B_SSH=$(exec_purwabaya assign-port --public-ip "$PUBLIC_IP" --public-port 2201 --local-ip "$B_IP" --local-port 22 --proto tcp | json_field "['id']")
pass "assigned $PUBLIC_IP:2201 -> $B_IP:22 (id=$ID_B_SSH)"
ID_C_SSH=$(exec_purwabaya assign-port --public-ip "$PUBLIC_IP" --public-port 2202 --local-ip "$C_IP" --local-port 22 --proto tcp | json_field "['id']")
pass "assigned $PUBLIC_IP:2202 -> $C_IP:22 (id=$ID_C_SSH)"

echo "=== 3/6: gateway's public IP answers HTTP, from the LAN (real IP, no port-publishing) ==="
BODY_B=$(lan_curl -s --max-time 5 "http://$PUBLIC_IP:8081/")
echo "$BODY_B" | grep -q "Hostname: backend-b" || fail "expected response from backend-b, got: $BODY_B"
pass "http://$PUBLIC_IP:8081/ -> answered by backend-b"
BODY_C=$(lan_curl -s --max-time 5 "http://$PUBLIC_IP:8082/")
echo "$BODY_C" | grep -q "Hostname: backend-c" || fail "expected response from backend-c, got: $BODY_C"
pass "http://$PUBLIC_IP:8082/ -> answered by backend-c"

echo "=== 4/6: gateway's public IP also answers SSH, forwarded to each backend (simulated real servers) ==="
WHO_B=$(ssh_check 2201 "$PUBLIC_IP") || fail "ssh via gateway:2201 failed"
[[ "$WHO_B" == "backend-b" ]] || fail "expected ssh via :2201 to reach backend-b, got '$WHO_B'"
pass "ssh $SSH_USER@$PUBLIC_IP -p 2201 -> backend-b"
WHO_C=$(ssh_check 2202 "$PUBLIC_IP") || fail "ssh via gateway:2202 failed"
[[ "$WHO_C" == "backend-c" ]] || fail "expected ssh via :2202 to reach backend-c, got '$WHO_C'"
pass "ssh $SSH_USER@$PUBLIC_IP -p 2202 -> backend-c"

echo "=== 5/6: backend-b/backend-c are NOT reachable except through the gateway ==="
public_client_curl -s -o /dev/null --max-time 3 "http://$B_IP/" 2>/dev/null \
  && fail "backend-b ($B_IP) should be unreachable directly from a public-net client" || true
pass "backend-b private IP unreachable from a public_net client (private_net is internal-only)"
public_client_curl -s -o /dev/null --max-time 3 "http://$C_IP/" 2>/dev/null \
  && fail "backend-c ($C_IP) should be unreachable directly from a public-net client" || true
pass "backend-c private IP unreachable from a public_net client"

echo "=== 6/6: this is a firewall, not just a port-forwarder -- blacklist blocks, deassign tears down one mapping at a time ==="
exec_purwabaya blacklist --public-ip "$PUBLIC_IP" --source-ip "$SHIM_IP" --port 8081 >/dev/null
lan_curl -s -o /dev/null --max-time 3 "http://$PUBLIC_IP:8081/" && fail "expected 8081 to be blocked for $SHIM_IP after blacklist" || true
pass "blacklisting the caller's source IP blocks it on port 8081 (curl now fails)"

# All four assignments share the same public IP, so cascade only fires on
# the last one standing -- the first three just remove their own mapping.
for id in "$ID_B_HTTP" "$ID_C_SSH" "$ID_B_SSH"; do
  CASCADED=$(exec_purwabaya deassign --id "$id" | json_field "['cascaded']")
  [[ "$CASCADED" == "False" ]] || fail "deassigning id=$id should not cascade while other mappings on $PUBLIC_IP remain"
done
pass "deassigned 3 of 4 mappings, no cascade while siblings remain (public IP still managed)"

lan_curl -s --max-time 5 "http://$PUBLIC_IP:8082/" | grep -q "Hostname: backend-c" \
  || fail "backend-c HTTP mapping should be untouched by the other three deassigns"
pass "backend-c HTTP mapping still works, untouched by the other teardowns"

CASCADED_LAST=$(exec_purwabaya deassign --id "$ID_C_HTTP" | json_field "['cascaded']")
[[ "$CASCADED_LAST" == "True" ]] || fail "deassigning the last mapping on $PUBLIC_IP should cascade"
pass "deassigning the last mapping cascades (full cleanup, including the blacklist entry)"

REMAINING=$(exec_purwabaya assigned | python3 -c "import json,sys;print(len(json.load(sys.stdin)))")
[[ "$REMAINING" == "0" ]] || fail "expected 0 assigned IPs after full teardown, got $REMAINING"
pass "assigned IPs list is empty -- full teardown confirmed"

echo
echo "=== ALL DOCKER E2E CHECKS PASSED ==="
