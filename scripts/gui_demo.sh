#!/usr/bin/env bash
# Sets up the environment for a purwabaya-gui demo/recording: builds both
# binaries, starts `serve` (needs sudo, for nftables) in the background,
# then launches the GUI in the foreground as the invoking (non-root) user
# so it keeps access to your desktop session — closing the GUI window
# tears the server + its nftables tables back down automatically.
#
# The actual demo itself (clicking through Assign/Firewall/Rate-limit/
# Logging tabs) isn't scripted here — that's driven live from the GUI.
#
# Session auth (see docs/sessionauth.md) defaults to disabled here for a
# quick "Get session (auth disabled)" click in the Connection tab; set
# DEMO_GUI_AUTH=1 to leave it on (the real default) and print the public
# key to paste into the GUI's "Session — auth enabled" fields instead.

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

if [[ $EUID -eq 0 ]]; then
  echo "run this as your normal desktop user, not root (sudo is invoked internally just for 'serve') -- otherwise the GUI won't have access to your display" >&2
  exit 1
fi

PORT="${PORT:-8080}"
AUTH="${DEMO_GUI_AUTH:-0}"

log() { echo "[gui-demo] $*"; }

cleanup() {
  log "stopping serve, cleaning up nftables tables"
  sudo pkill -f "purwabaya serve" 2>/dev/null || true
  sleep 0.3
  sudo nft delete table ip purwabaya_nat 2>/dev/null || true
  sudo nft delete table ip purwabaya_filter 2>/dev/null || true
}
trap cleanup EXIT

log "building purwabaya + purwabaya-gui"
make build
make build-gui

log "starting server on :$PORT (sudo)"
if [[ "$AUTH" == "1" ]]; then
  sudo ./purwabaya serve --addr ":$PORT" &
else
  sudo PURWABAYA_SESSION_AUTH=0 ./purwabaya serve --addr ":$PORT" &
fi
sleep 1

echo
echo "Connection tab settings:"
echo "  Base URL: http://localhost:$PORT/api/v1"
if [[ "$AUTH" == "1" ]]; then
  echo "  Session auth is ON. Paste this public key into 'Server public key (PEM)',"
  echo "  pick any session id, then click 'Create session (auth enabled)':"
  echo
  sudo ./purwabaya session-pubkey   # the key file is root-owned, 0600 -- see internal/sessionauth
else
  echo "  Session auth is OFF for this demo -- just click 'Get session (auth disabled)'."
fi
echo

log "launching GUI (close its window when you're done to tear everything down)"
./purwabaya-gui
