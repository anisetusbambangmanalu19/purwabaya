#!/bin/sh
set -e

# Compose sets this via `sysctls:`; this is just a belt-and-suspenders
# fallback in case that's not honored on a given host/Docker version.
sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true

ssh-keygen -A >/dev/null 2>&1 || true

# purwabaya's own HTTP API, up automatically -- no docker exec / ssh needed
# to start using it. Logs to stdout so `docker compose logs gateway` shows
# the audit trail too.
purwabaya serve --addr 0.0.0.0:8080 &

echo "gateway ready: ip_forward=$(cat /proc/sys/net/ipv4/ip_forward)"
echo "purwabaya HTTP API: http://<this-host>:8080 (see docker-compose.yml ports)"
echo "sshd starting: test users 'demo'/'equnix', password 'demo123' (test-only, see README)"
exec /usr/sbin/sshd -D -e
