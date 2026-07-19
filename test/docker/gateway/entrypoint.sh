#!/bin/sh
set -e

# Compose sets this via `sysctls:`; this is just a belt-and-suspenders
# fallback in case that's not honored on a given host/Docker version.
sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true

echo "gateway ready: ip_forward=$(cat /proc/sys/net/ipv4/ip_forward)"
exec sleep infinity
