#!/usr/bin/env bash
# Test-only convenience: give the gateway container a secondary IP on
# public_net so you can nftool-assign it to a backend and actually reach
# it from outside.
#
# nftool deliberately never does this itself (BR-08: a public IP must
# never be an interface alias). In a real deployment, the upstream router
# that's been allocated the IP block routes it to the gateway's real,
# single interface -- nftool only reacts once the packet already arrived.
# This single-bridge demo has no such router, so without *something*
# making 203.0.113.1x "arrive" at the gateway at all, nftool's DNAT/filter
# rules never even see the traffic (confirmed: assigning an address that
# isn't reachable at L2/L3 does nothing wrong -- there's simply no path
# for the packet to take). A secondary alias is the simplest fix for that
# gap in *this* sandbox; it is not what you'd do in production.
#
# Usage: ./add-public-ip.sh 203.0.113.12
set -euo pipefail

IP="${1:?usage: add-public-ip.sh <ip-in-203.0.113.0/28, e.g. .11-.14>}"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_DIR"

docker compose exec -T gateway ip addr add "$IP/28" dev eth0 2>&1 \
  | grep -v "File exists" || true

echo "done -- $IP is now aliased on the gateway's eth0."
echo "next: docker compose exec gateway nftool assign-... --public-ip $IP ..."
