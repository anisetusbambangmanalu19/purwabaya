#!/bin/sh
set -e

# Docker gives every container on this network a default route via its
# own bridge gateway (the host), not via the purwabaya gateway container --
# so a reply here would try to leave directly through the host, which
# `internal: true` on private_net correctly refuses (that's the whole
# point of the isolation). A real backend behind a real NAT gateway
# routes through the gateway, not around it, so we replicate that here:
if [ -n "${GATEWAY_IP:-}" ]; then
  ip route replace default via "$GATEWAY_IP" dev eth0
fi

# Simple HTTP responder that identifies itself, same "Hostname: X" format
# the e2e test greps for regardless of which backend answered.
echo "Hostname: $(hostname)" > /var/www/index.html
echo "This is a simulated backend server (test-only), reachable only via the purwabaya gateway." >> /var/www/index.html
python3 -m http.server 80 --directory /var/www &

ssh-keygen -A >/dev/null 2>&1 || true
echo "sshd starting: test user 'demo' / password 'demo123' (test-only, private_net is internal-only)"
exec /usr/sbin/sshd -D -e
