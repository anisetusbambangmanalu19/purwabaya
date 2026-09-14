# purwabaya

Public-IP NAT & per-public-IP firewall gateway on top of Linux **nftables**.
Manages NAT (host-dedicated or per-port) and default-deny firewall policy
per public IP, exposed as both a CLI and an HTTP JSON API for an external
orchestrator (e.g. "Caraka Cloud").

## Architecture in one paragraph

There is no database. The live kernel `nf_tables` ruleset *is* the only
state purwabaya has. Every mutation (assign, whitelist, rate-limit, ...)
reads the current ruleset back (`nft -j list table`), decoding small
metadata packed into each rule's `comment` field (ID, type, proto,
created-at — capped at 128 bytes by the kernel, so only what can't be
recovered from the rule's own match/verdict expressions is stored there),
builds a small, targeted add/insert/delete `nft(8)` script for just that
one mutation, and reloads it atomically via `nft -f -`. See
[internal/nftx](internal/nftx) for the render/load engine and
[docs/nftx.md](docs/nftx.md) for the generated package doc.

```
Caller (CLI or HTTP) -> Manager (validation, cascade/redundancy rules)
                       -> nftx.LoadState()   (nft -j list table, read comments back)
                       -> nftx.LoadHandles() (rule handles, for anchoring inserts/deletes)
                       -> nftx/incremental.go (build a small add/insert/delete script
                                                for just this one mutation)
                       -> nftx.Apply()       (nft -f -, atomic reload)
```

## Requirements

- Linux with `nf_tables` support, running as root / `CAP_NET_ADMIN`.
- Go 1.25+.
- The `nft` binary (nftables package) on `PATH`.
- No other dependencies — the root module has zero external Go packages
  (the optional `cmd/purwabaya-gui` desktop GUI is a separate Go module
  with its own dependencies — see [GUI](#gui) below).
- `CAP_NET_RAW` too, only if you turn on the [ARP proxy](#arp-proxy)
  (`serve --arp-proxy-iface`).

## Build

```sh
make build       # -> ./purwabaya
make build-gui   # -> ./purwabaya-gui (desktop GUI, see "GUI" below — separate Go module)
make test        # unit-level (skips anything needing root)
make test-root   # full test suite, including real-kernel integration tests
make smoke       # end-to-end acceptance test (see below)
make docs        # regenerate docs/*.md from Go doc comments
```

## CLI

Every HTTP API function has a 1:1 CLI subcommand, useful for manual testing
independent of the HTTP layer:

```sh
sudo ./purwabaya assign-host-block --public-ip 203.0.113.10 --local-ip 10.0.0.10
sudo ./purwabaya assign-host-passthru --public-ip 203.0.113.20 --local-ip 10.0.0.20
sudo ./purwabaya assign-port --public-ip 203.0.113.30 --public-port 8080 \
    --local-ip 10.0.0.30 --local-port 80 --proto tcp
sudo ./purwabaya whitelist --public-ip 203.0.113.10 --source-ip 198.51.100.5
sudo ./purwabaya blacklist --public-ip 203.0.113.20 --source-ip 198.51.100.9
sudo ./purwabaya firewall-list --public-ip 203.0.113.10
sudo ./purwabaya assigned
sudo ./purwabaya rate-limit --public-ip 203.0.113.10 --rate 500 --burst 100
sudo ./purwabaya logging --public-ip 203.0.113.10 --enabled true
sudo ./purwabaya deassign --sequence <sequence>
```

All commands print JSON to stdout; errors print `{"error","code"}` to
stdout and exit 1. `purwabaya -h` lists every flag.

**Dry run.** Every mutating command takes `--dry-run`: it computes the full
would-be `nft(8)` script, syntax-checks it with `nft -c -f` (never touching
the live ruleset), writes it to a temp `.conf` file, and returns that path
instead of applying anything —

```sh
sudo ./purwabaya assign-port --public-ip 203.0.113.30 --public-port 8080 \
    --local-ip 10.0.0.30 --local-port 80 --proto tcp --dry-run
# {"id": 5, "dry_run": true, "dry_run_path": "/tmp/purwabaya-dryrun-....conf"}
cat /tmp/purwabaya-dryrun-....conf   # review, then re-run the same command without --dry-run
```

The file opens with a unified diff against the *current* live ruleset (as
`#` comments, harmless to `nft -c -f`), so you see exactly what would
change before applying anything:

```
# --- diff vs current live ruleset ---
# --- current-live-ruleset
# +++ would-be-ruleset
# @@ -26,6 +26,7 @@
#  	chain inbound {
#  		type filter hook prerouting priority -110;
#  		# --- 203.0.113.240 ---
# +		ip daddr 203.0.113.240 ip saddr 198.51.100.1 accept comment "id=2;..."
#  
#  		ip daddr @managed_ips drop
#  	}
# --- end diff ---

add table ip purwabaya_nat
...full script follows...
```

**Audit log.** `--log-file path` (or `$PURWABAYA_LOG_FILE`) sends purwabaya's
audit trail — every CLI command or HTTP call, with session id and outcome,
per brief §9 — to a file instead of stderr:

```sh
sudo ./purwabaya assigned --log-file /var/log/purwabaya/audit.log
sudo ./purwabaya serve --log-file /var/log/purwabaya/audit.log ...
```

**Backups.** Every real (non-dry-run) apply snapshots the exact live
`purwabaya_nat`/`purwabaya_filter` state (`nft list table`, not our own re-render)
to a timestamped file **before** making any change. If the snapshot fails,
the apply is refused rather than proceeding unbacked-up. `serve` also takes
one final snapshot on shutdown (SIGINT/SIGTERM) as a safety net for
whatever's live at that point — this doesn't touch the ruleset itself, which
stays loaded in the kernel regardless of `serve` exiting; only a reboot
clears it (see "Known v1 limitations"). Default location
is `/var/backups/purwabaya`; override with `--backup-dir path` (or
`$PURWABAYA_BACKUP_DIR`). Restore any snapshot directly with `nft -f`:

```sh
sudo ./purwabaya assign-port ... --backup-dir /mnt/backups/purwabaya
ls /var/backups/purwabaya/
# purwabaya-backup-20260719T021518.820404742Z.conf
sudo nft -f /var/backups/purwabaya/purwabaya-backup-20260719T021518.820404742Z.conf   # roll back
```

## GUI

`cmd/purwabaya-gui` is a [Fyne](https://fyne.io)-based desktop front-end
over the assignment/ACL management subset of the HTTP API below (assign/
deassign, whitelist/blacklist, `/assigned`, rate-limit, logging) — a
convenience for operators who'd rather click than `curl`. It's a
**separate Go module** (its own `go.mod`/`go.sum` under
`cmd/purwabaya-gui/`) so the root module stays zero-external-Go-deps;
Fyne is the one dependency this repo has, and it's fully contained there.

```sh
# one-time system packages Fyne needs to compile (cgo + OpenGL/GLFW):
sudo apt-get install -y pkg-config gcc libgl1-mesa-dev xorg-dev libxkbcommon-dev libwayland-dev

make build-gui   # -> ./purwabaya-gui
./purwabaya-gui
```

It talks to a `purwabaya serve` instance over plain HTTP — point its
Connection tab at that server's `--addr` (plus `/api/v1`) and either grab
an opaque session id (session auth disabled) or paste the server's public
key + a session id of your choosing (session auth enabled, the default —
see [Session header](#session-header) below) to bootstrap `X-Session-Id`.
It does not touch billing, replication, or sync endpoints — those are
Caraka Cloud's job, not an interactive operator's.

## HTTP API

```sh
sudo ./purwabaya serve --addr :8080 \
    --replicas http://mainwall-2:8080 --mode eventual --node-id 1
```

Full route list, request/response schemas, and error codes are in
[openapi.yaml](openapi.yaml) (OpenAPI 3.0). Summary:

| Method & path | Purpose |
|---|---|
| `POST /api/v1/assign/host-block` | full-host NAT, default-block |
| `POST /api/v1/assign/host-passthru` | full-host NAT, default-open |
| `POST /api/v1/assign/port` | single port/proto mapping, auto-whitelisted |
| `POST /api/v1/deassign` | remove by ID, cascades per §2 rules |
| `POST /api/v1/firewall/whitelist` / `/blacklist` | firewall exceptions |
| `GET /api/v1/firewall?public_ip=...` | list exceptions for one IP |
| `GET /api/v1/assigned` | list every managed IP + mode + settings |
| `POST /api/v1/rate-limit` | volumetric rate limit per IP |
| `POST /api/v1/logging` | drop-only logging on/off per IP |
| `POST /api/v1/session` | create an opaque session id (convenience) |
| `GET /api/v1/sync-status` / `POST /api/v1/resync` | replication recovery |
| `POST /api/v1/billing/restore` | reload the egress ledger from `--checkpoint-path` on demand |

Every mutating endpoint also takes `"dry_run": true` in its JSON body: same
write-and-syntax-check-a-temp-.conf behavior as the CLI's `--dry-run`
(nothing applied, nothing replicated to peers), response gains
`dry_run`/`dry_run_path`.

Every request — accepted or rejected — is written to the audit log
(`--log-file`, see CLI section above) with method, path, session id,
status, and duration, satisfying brief §9's "record which session did X".

### Session header

By default, `serve` requires real session authentication (see
[docs/sessionauth.md](docs/sessionauth.md)): purwabaya loads/generates an
RSA-2048 keypair (`--session-key-path`, default
`/var/lib/purwabaya/session.pem`), a client fetches the public key
(`purwabaya session-pubkey`, or any PEM tool against that file — there is
deliberately no HTTP endpoint serving it), encrypts its own chosen session
id with it (RSA-OAEP/SHA-256), and `POST`s the ciphertext to
`/api/v1/session`. From then on `X-Session-Id` must be that same
ciphertext, decrypted and checked on every request against an in-memory
store with a 3-minute sliding idle timeout — a missing/invalid one gets
`400 ERR_SESSION_REQUIRED` or `401 ERR_SESSION_INVALID`.

Set `$PURWABAYA_SESSION_AUTH` to `0`/`false`/`off`/`no` on `serve` to
disable this entirely: `X-Session-Id` is then not required or checked at
all (a full no-op passthrough, not merely presence-only) — every request
goes straight through regardless of the header.

### Deployment note — read before exposing this anywhere

Even with session auth on (the default), it only raises the bar against a
caller already on the segment — it is not a substitute for network
isolation. **This API must only be reachable from the private network
segment the orchestrator (Caraka Cloud) runs in**, regardless of which
session mode is in use. Do not expose it publicly. If stronger guarantees are needed
later (mTLS between the orchestrator and this service), add that as a
layer in front of this API — it is additive, not a change to the business
logic.

### Replication ("mainwall")

Every mutating call is forwarded to configured peers after applying
locally, using the same ID the primary generated (so both nodes agree on
IDs — sent as the `X-Assigned-Id` header on the forwarded call, never a
body field; a normal caller never sees or sends it). A replica does not
re-forward a request it received via replication (`X-Replicated-From`
header, loop prevention).

- **Eventual (default)**: primary replies immediately; the replica push
  retries in the background with a bounded attempt count. Failures show up
  in `GET /api/v1/sync-status`; `POST /api/v1/resync {"replica": "..."}`
  retries them.
- **Strict**: the primary's response only succeeds once the replica also
  confirms. An outage on the replica blocks the primary too — pick this
  only if that trade-off is acceptable.

Resync is a retry of currently-pending operations, not a full state
diff/reconciliation — the assign/whitelist/etc. endpoints reject
re-creating something that already exists, so a replica that's been down
long enough to fully diverge should be rebuilt from scratch rather than
resynced.

**Bootstrap on startup.** Push/Resync only ever cover mutations going
forward — they never backfill state that existed before a peer was added.
To close that gap, every time `serve` starts with `--replicas` set, it
also replays its entire current state (every assignment, ACL entry, and
rate-limit/logging setting) to each configured peer in the background, so
a fresh or catching-up replica ends up consistent without any manual
step. This runs on every startup, not just the first time — it's
idempotent, since anything a peer already has just gets a `409` (treated
as "already caught up," not an error) — and it's additive only: it never
removes state a peer has that the primary doesn't. A replica that's
diverged enough to have stale extra state should still be rebuilt from
scratch, same as with Resync.

### Billing checkpoint

`serve` maintains an in-memory egress ledger (one `EgressRecord{Timestamp,
UserID, BytesEgress, AssignmentID}` per assignment — keyed on
`AssignmentID`, not `UserID`, since one user can have several
simultaneous assignments each with their own independent kernel counter;
`GET /billing` sums them per user) and periodically **appends** a
timestamped snapshot of it to disk, then **resets every assignment's
kernel egress counter to zero**. So `BytesEgress`/`GET /billing` is
**egress since the last checkpoint**, not a lifetime total — each
`CheckpointEntry` in the log represents one period's traffic, and the
full history is the sequence of entries in the file, not a single
ever-growing number:

```sh
sudo ./purwabaya serve \
  --checkpoint-path /mnt/nvme/billing/checkpoint.gob --checkpoint-interval 1h
```

- `--checkpoint-path` (default `/mnt/nvme/billing/checkpoint.gob`) —
  where the checkpoint log lives. The directory is created automatically
  if it doesn't exist yet.
- `--checkpoint-interval` (default `1h`) — how often the background loop
  appends a fresh snapshot and flushes the counters it just captured
  (see below) — this is the billing period length, not just a
  housekeeping cadence, so it defaults to hourly rather than the
  short/frequent interval it used to be.
- **Append-only, not overwrite**: every tick adds a new
  `CheckpointEntry{Timestamp, Records}` to the file rather than replacing
  the previous one, so the file accumulates a history of what the ledger
  looked like at each tick — it grows over time (no retention/rotation
  policy yet, same open question as `internal/pipelog`'s transaction
  log).
- **Flush after snapshot**: right after a tick's entry is appended,
  every assignment it just captured gets its named kernel egress counter
  reset via `nft reset counter` (one counter at a time, atomic
  read-then-zero at the kernel level — never `nft reset counters table`,
  which would also reset the unrelated per-IP ingress counter `internal/counter`
  uses for its own JSONL/InfluxDB output). If a reset fails for some
  assignment it's logged and the rest still get reset — the snapshot was
  already safely written before any reset was attempted, so a reset
  failure never loses data, at worst it just means that one assignment's
  next period double-counts a bit of carryover.
- Restored automatically at startup, before the HTTP server starts
  accepting traffic — reads every entry in the file and restores from the
  **last** (most recent) one. A missing file is a fresh start (not an
  error); a corrupt/unreadable one is logged and non-fatal, starting with
  an empty ledger, same tolerant posture as everything else here.
- `POST /billing/restore` re-triggers a restore on demand against an
  already-running server, always from the configured `--checkpoint-path`
  (see the HTTP API table above) — replaces the in-memory ledger
  wholesale (from the latest checkpoint entry), not a merge.

### Counters

`serve` runs a background collector (`internal/counter`) that polls every
managed IP's nftables packet/byte counters on an interval and writes each
poll as one JSON line to `/var/log/purwabaya/counters.json`:

```sh
sudo ./purwabaya serve --counter-interval 5s
# {"timestamp":"2026-07-23T04:00:00Z","counters":{"203.0.113.10":{"packets":42,"bytes":3600}}}
```

- `--counter-interval` (default `60s`) — polling interval.
- `--no-counters` — disable collection entirely (no file is created).

### ARP proxy

`serve --arp-proxy-iface eth0` starts a background responder
(`internal/arpproxy`) that answers ARP requests on `eth0` for every public
IP that currently has an Assignment, replying with `eth0`'s own MAC. This
is how a real deployment (see BR-08) makes an assigned public IP L2-reachable
without purwabaya ever adding it as an interface address — the upstream
router still owns routing the block to this box; the proxy only answers
the "who has this IP" question once packets are already arriving here.

It never calls into Manager/nftx's assign/deassign path directly: like the
counter collector, it polls `nftx.LoadState` on `--arp-proxy-interval`
(default `30s`) and diffs the live public-IP set against what it's
currently answering for, so a restarted proxy self-heals from kernel state
rather than depending on a call it might have missed.

```sh
sudo ./purwabaya serve --arp-proxy-iface eth0 --arp-proxy-interval 10s
```

- Disabled by default — omitting `--arp-proxy-iface` (or leaving it empty)
  skips it entirely; no raw socket is opened.
- Needs `CAP_NET_RAW` in addition to the `CAP_NET_ADMIN` purwabaya already
  requires for nftables (the systemd unit below needs `AmbientCapabilities`
  updated to include it if you turn this on).
- If `eth0` isn't the interface the upstream router's ARP requests for
  these IPs actually arrive on, this answers nothing — point it at
  whichever interface faces the router, same interface a kernel-level
  `proxy_arp` sysctl would need.

### TCP pipe logging

`serve` tracks individual TCP connections ("pipes") through every managed
public IP and persists them as two gob files an external system ("Caraka
Cloud") pulls and ingests — a periodic snapshot of currently-open pipes,
and an append-only log of finished ones:

```sh
sudo ./purwabaya serve \
  --pipe-snapshot-path /mnt/nvme/pipelog/snapshot.gob --pipe-snapshot-interval 60s \
  --pipe-transaction-path /mnt/nvme/pipelog/transactions.gob
```

Data source is nftables' own `log` statement, not `conntrack` — same
"shell out to a CLI tool, never link netlink directly" approach as the
rest of purwabaya, just applied to log-reading. Two non-terminating log
rules (`internal/nftx`'s `synLogRuleText`/`finLogRuleText`) are added
alongside every public IP's ingress counter at first assignment, and
removed on full cascade, same lifecycle. `internal/pipelog` tails
`journalctl -kf` for the resulting `PWSYN`/`PWFIN` lines:

- **SYN** opens a pipe in memory only — nothing is written to the
  transaction file yet.
- **FIN** closes it and appends a `Transaction` (start/end timestamp,
  client IP, public IP, ports) to `--pipe-transaction-path`. A FIN with no
  matching open pipe (e.g. purwabaya started after the connection did) is
  silently ignored.
- The snapshot (`--pipe-snapshot-path`, every `--pipe-snapshot-interval`)
  is a safety net for whatever's still open, restored on startup the same
  tolerant way the billing checkpoint is — a missing/corrupt file just
  means starting with an empty live set, not a failed startup.

Only the client → public IP direction is tracked (the `inbound` chain
sees the real client IP pre-DNAT); there's no retention/rotation policy
for the transaction file yet, it's expected to keep growing until Caraka
Cloud's own read offset makes that unnecessary.

## Running as a systemd service

```sh
sudo make install          # builds + installs /usr/local/bin/purwabaya
sudo make install-service  # installs deploy/systemd/purwabaya.service, daemon-reload
sudo systemctl enable --now purwabaya
sudo systemctl status purwabaya
journalctl -u purwabaya -f
```

The unit runs `purwabaya serve --addr :8080 --log-file /var/log/purwabaya/audit.log
--backup-dir /var/backups/purwabaya` (creating both directories on start),
restarts on failure, and grants `CAP_NET_ADMIN` via `AmbientCapabilities`
rather than running the whole process as an unconstrained root shell. Edit
`deploy/systemd/purwabaya.service` before installing (or drop an override in
`/etc/systemd/system/purwabaya.service.d/`) to set `--replicas`, `--mode`, or
`--node-id` for a mainwall primary/replica pair. Reapply after any change:

```sh
sudo systemctl daemon-reload
sudo systemctl restart purwabaya
```

To remove: `sudo systemctl disable --now purwabaya && sudo rm /etc/systemd/system/purwabaya.service && sudo systemctl daemon-reload`.

## nftables layout

```
table ip purwabaya_nat {
    chain prerouting  { type nat hook prerouting  priority -100; }  # DNAT
    chain postrouting { type nat hook postrouting priority  100; }  # SNAT
}
table ip purwabaya_filter {
    set managed_ips { type ipv4_addr; }
    chain inbound {
        type filter hook prerouting priority -110;   # BEFORE dstnat (-100)
        # per IP: rate-limit drop -> blacklist drop -> accept-all -> whitelist accept
        ip daddr @managed_ips drop                   # final, silent
    }
}
```

The filter chain runs at `-110`, before DNAT's `-100`, so every allow/drop
decision is made against the real public IP — not the post-NAT local
address. See [internal/nftx/render.go](internal/nftx/render.go) for the
exact rule text per case (host block/passthru, per-port tcp/udp/icmp/any).

## Known v1 limitations

- IPv4 only.
- One public IP is either host-dedicated (block/passthru) *or* a set of
  port assignments — never both at once.
- Rules are in-memory to the kernel only; they do not survive a reboot
  natively. If you want that, have your init system re-run the CLI's
  assign calls at boot, or point `/etc/nftables.conf`'s `include` at a
  snapshot — purwabaya itself doesn't manage persistence across reboots.
- Rate-limit is a blunt volumetric guard (`limit rate over N/second burst
  M`), not per-source-IP or adaptive.
- Logging only records dropped packets (rate-limit or blacklist drops),
  never accepted traffic — deep inspection is out of scope, delegate to a
  reverse proxy downstream.

## Testing against the real kernel

`internal/manager/manager_integration_test.go` drives the real `nf_tables`
subsystem (not a mock) and needs root:

```sh
make test-root
```

`scripts/smoke_test.sh` is the full acceptance test: a CLI-driven
assign/whitelist/port/cascade flow, then a genuine two-node HTTP
primary/replica test using network namespaces (nf_tables state is
per-netns, so that's the only way to get two independent "nodes" without
two machines) — confirming a mutation made on the primary shows up on the
replica with the identical ID and that the replica doesn't loop the
forward. Run via `make smoke`.

## Docker end-to-end test

`test/docker/` is a 3-container demo of purwabaya as a real NAT/firewall
gateway, not just against the CLI in isolation:

```
LAN (192.168.1.0/24)  ---- public_net (ipvlan on wlp1s0) ---- [gateway: purwabaya, cap_add NET_ADMIN]
                                                                  |
                                                         private_net (10.10.10.0/28, internal: true)
                                                                  |
                                                       backend-b (.11)   backend-c (.12)
                                                       (sshd + http, simulated real servers)
```

- **gateway** runs purwabaya, built from this repo's own source, and gets a
  genuine LAN address (`192.168.1.240`) via `public_net`'s `ipvlan`
  driver — a real L2 presence on the host's own physical interface, not
  a docker-internal bridge behind a NAT/port-publish. `ipvlan` rather
  than `macvlan` specifically because most WiFi parents (common for a
  dev box) silently drop macvlan's per-container MAC addresses; ipvlan
  shares the parent's MAC.
- **backend-b/backend-c** simulate real servers (sshd + a tiny HTTP
  responder), reachable *only* through the gateway — `private_net` is
  `internal: true` (Docker never routes it anywhere else), and each
  backend's default route points at the gateway container, not Docker's
  own bridge gateway, exactly like a real backend behind a real NAT
  gateway routes through it, not around it.

**`docker-compose.yml`'s `parent: wlp1s0` and `subnet: 192.168.1.0/24`
are this host's actual LAN interface/subnet — edit both to match yours
before use** (`ip route show default` tells you the interface; pick an
IP in your subnet that's actually free).

```sh
cd test/docker
sudo bash run_test.sh
```

The script forwards both HTTP (80) and SSH (22) from the gateway's real
LAN IP to each backend on different ports, confirms the private IPs are
unreachable from a genuine public-side client (a throwaway container on
`public_net` — a real security boundary, since `private_net` is a
completely separate Docker network that client has no route to either
way), blacklists the caller to show this is a firewall and not just a
port-forwarder, and tears down all four mappings one at a time to
exercise the cascade rule (no cascade while sibling mappings on the same
public IP remain; cascade on the last one). Everything is destroyed on
exit via a trap, successful or not — including a host-side `ipvlan` shim
interface the script creates purely so the docker host itself (which,
per a well-known ipvlan/macvlan limitation, can't otherwise reach its own
ipvlan children) can run these checks; a real separate LAN machine has
no such problem and needs no shim, just:

```sh
ssh equnix@192.168.1.240                      # or user 'demo' -- password demo123 (test-only)
curl http://192.168.1.240:8080/api/v1/assigned -H "X-Session-Id: x"
```

`purwabaya serve` starts automatically in the gateway's entrypoint — no
`docker compose exec` needed to start using the HTTP API; it's up as
soon as the container is healthy. `demo`/`equnix` on the gateway have
passwordless `sudo` (this is a throwaway test container, not a real
deployment target — see BR-07 in the FSD on why the real API must never
be exposed like this). Both backend-b and backend-c also get an `equnix`
user for consistency, though they're only ever reachable via the
gateway's port-forwards, never directly.

**Why not just assign a second public IP without touching interface
config at all?** purwabaya deliberately never does (BR-08) — a real
deployment relies on the upstream router already routing the block to
the gateway's one interface before purwabaya's rules ever see the packet.
Reproducing that *without* an alias inside this demo would need proxy
ARP, which turns out not to work in either Docker networking mode
available here: Docker's bridge driver locks the per-interface
`proxy_arp` sysctl unless set through a driver-specific mechanism that
didn't take effect in testing; `ipvlan`/`macvlan` bypass classic ARP
proxying entirely by design (the driver delivers frames per-slave via
its own internal table, not a shared broadcast domain). Both was
confirmed by hand, not assumed. This isn't a real limitation outside a
nested container sandbox — on the bare-metal/VM box purwabaya actually
targets, proxy ARP works normally, same as any real NAT gateway software.
This demo therefore only exercises the gateway's own aliased IP
(`192.168.1.240`).
