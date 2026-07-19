# nftool

Public-IP NAT & per-public-IP firewall gateway on top of Linux **nftables**.
Manages NAT (host-dedicated or per-port) and default-deny firewall policy
per public IP, exposed as both a CLI and an HTTP JSON API for an external
orchestrator (e.g. "Caraka Cloud").

## Architecture in one paragraph

There is no database. The live kernel `nf_tables` ruleset *is* the only
state nftool has. Every mutation (assign, whitelist, rate-limit, ...)
reads the current ruleset back (`nft -j list table`), decoding small
metadata packed into each rule's `comment` field (ID, type, proto,
created-at — capped at 128 bytes by the kernel, so only what can't be
recovered from the rule's own match/verdict expressions is stored there),
mutates that in-memory model, re-renders the *entire* desired ruleset as
an `nft(8)` script, and reloads it atomically via `nft -f -`. See
[internal/nftx](internal/nftx) for the render/load engine and
[docs/nftx.md](docs/nftx.md) for the generated package doc.

```
Caller (CLI or HTTP) -> Manager (validation, cascade/redundancy rules)
                       -> nftx.LoadState()   (nft -j list table, read comments back)
                       -> mutate in memory
                       -> nftx.Render()      (build full nft(8) script)
                       -> nftx.Apply()       (nft -f -, atomic reload)
```

## Requirements

- Linux with `nf_tables` support, running as root / `CAP_NET_ADMIN`.
- Go 1.25+.
- The `nft` binary (nftables package) on `PATH`.
- No other dependencies — the module has zero external Go packages.

## Build

```sh
make build       # -> ./nftool
make test        # unit-level (skips anything needing root)
make test-root   # full test suite, including real-kernel integration tests
make smoke       # end-to-end acceptance test (see below)
make docs        # regenerate docs/*.md from Go doc comments
```

## CLI

Every HTTP API function has a 1:1 CLI subcommand, useful for manual testing
independent of the HTTP layer:

```sh
sudo ./nftool assign-host-block --public-ip 203.0.113.10 --local-ip 10.0.0.10
sudo ./nftool assign-host-passthru --public-ip 203.0.113.20 --local-ip 10.0.0.20
sudo ./nftool assign-port --public-ip 203.0.113.30 --public-port 8080 \
    --local-ip 10.0.0.30 --local-port 80 --proto tcp
sudo ./nftool whitelist --public-ip 203.0.113.10 --source-ip 198.51.100.5
sudo ./nftool blacklist --public-ip 203.0.113.20 --source-ip 198.51.100.9
sudo ./nftool firewall-list --public-ip 203.0.113.10
sudo ./nftool assigned
sudo ./nftool rate-limit --public-ip 203.0.113.10 --rate 500 --burst 100
sudo ./nftool logging --public-ip 203.0.113.10 --enabled true
sudo ./nftool deassign --id <id>
```

All commands print JSON to stdout; errors print `{"error","code"}` to
stdout and exit 1. `nftool -h` lists every flag.

**Dry run.** Every mutating command takes `--dry-run`: it computes the full
would-be `nft(8)` script, syntax-checks it with `nft -c -f` (never touching
the live ruleset), writes it to a temp `.conf` file, and returns that path
instead of applying anything —

```sh
sudo ./nftool assign-port --public-ip 203.0.113.30 --public-port 8080 \
    --local-ip 10.0.0.30 --local-port 80 --proto tcp --dry-run
# {"id": 5, "dry_run": true, "dry_run_path": "/tmp/nftool-dryrun-....conf"}
cat /tmp/nftool-dryrun-....conf   # review, then re-run the same command without --dry-run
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

add table ip nftool_nat
...full script follows...
```

**Audit log.** `--log-file path` (or `$NFTOOL_LOG_FILE`) sends nftool's
audit trail — every CLI command or HTTP call, with session id and outcome,
per brief §9 — to a file instead of stderr:

```sh
sudo ./nftool assigned --log-file /var/log/nftool/audit.log
sudo ./nftool serve --log-file /var/log/nftool/audit.log ...
```

**Backups.** Every real (non-dry-run) apply snapshots the exact live
`nftool_nat`/`nftool_filter` state (`nft list table`, not our own re-render)
to a timestamped file **before** making any change. If the snapshot fails,
the apply is refused rather than proceeding unbacked-up. Default location
is `/var/backups/nftool`; override with `--backup-dir path` (or
`$NFTOOL_BACKUP_DIR`). Restore any snapshot directly with `nft -f`:

```sh
sudo ./nftool assign-port ... --backup-dir /mnt/backups/nftool
ls /var/backups/nftool/
# nftool-backup-20260719T021518.820404742Z.conf
sudo nft -f /var/backups/nftool/nftool-backup-20260719T021518.820404742Z.conf   # roll back
```

## HTTP API

```sh
sudo ./nftool serve --addr :8080 \
    --replicas http://mainwall-2:8080 --mode eventual --node-id primary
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
| `POST /api/v1/session` | mint an opaque session id (convenience) |
| `GET /api/v1/sync-status` / `POST /api/v1/resync` | replication recovery |

Every mutating endpoint also takes `"dry_run": true` in its JSON body: same
write-and-syntax-check-a-temp-.conf behavior as the CLI's `--dry-run`
(nothing applied, nothing replicated to peers), response gains
`dry_run`/`dry_run_path`.

Every request — accepted or rejected — is written to the audit log
(`--log-file`, see CLI section above) with method, path, session id,
status, and duration, satisfying brief §9's "record which session did X".

### Session header (not authentication)

Every request must carry `X-Session-Id: <opaque string>`; a missing/empty
header is rejected with `400`. **This is presence-only** — nftool does not
verify who holds that session id. It exists purely for audit ("which
session did X"), matching every mutation. Real access control is
network-level.

### Deployment note — read before exposing this anywhere

Because there is no identity verification behind `X-Session-Id`, **this
API must only be reachable from the private network segment the
orchestrator (Caraka Cloud) runs in.** Do not expose it publicly, and do
not treat the session header as a substitute for authentication. If
stronger guarantees are needed later (mTLS between the orchestrator and
this service), add that as a layer in front of this API — it is additive,
not a change to the business logic.

### Replication ("mainwall")

Every mutating call is forwarded to configured peers after applying
locally, using the same ID the primary generated (so both nodes agree on
IDs — see the optional `id` field in the OpenAPI request schemas). A
replica does not re-forward a request it received via replication
(`X-Replicated-From` header, loop prevention).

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

## nftables layout

```
table ip nftool_nat {
    chain prerouting  { type nat hook prerouting  priority -100; }  # DNAT
    chain postrouting { type nat hook postrouting priority  100; }  # SNAT
}
table ip nftool_filter {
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
  snapshot — nftool itself doesn't manage persistence across reboots.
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

`test/docker/` is a 3-container demo of nftool as a real NAT/firewall
gateway, not just against the CLI in isolation:

```
host  ---- public_net (203.0.113.0/28) ---- [gateway: nftool, cap_add NET_ADMIN]
                                                |
                                       private_net (10.10.10.0/28, internal: true)
                                                |
                                      backend-b (.11)   backend-c (.12)
                                      (sshd + http, simulated real servers)
```

- **gateway** runs nftool, built from this repo's own source.
- **backend-b/backend-c** simulate real servers (sshd + a tiny HTTP
  responder), reachable *only* through the gateway — `private_net` is
  `internal: true` (Docker never routes it anywhere else), and each
  backend's default route points at the gateway container, not Docker's
  own bridge gateway, exactly like a real backend behind a real NAT
  gateway routes through it, not around it.
- The gateway's public IP is reachable from the docker host directly
  (ordinary bridge network — the same relationship an operator on the
  same segment as a real gateway would have).

```sh
cd test/docker
sudo bash run_test.sh
```

The script forwards both HTTP (80) and SSH (22) from the gateway's public
IP to each backend on different ports, confirms the private IPs are
unreachable from a genuine public-side client (a throwaway container on
`public_net` — not the docker host itself, which as the bridges' own
owner keeps some incidental access Docker doesn't fully firewall off),
blacklists the caller to show this is a firewall and not just a
port-forwarder, and tears down all four mappings one at a time to
exercise the cascade rule (no cascade while sibling mappings on the same
public IP remain; cascade on the last one). Everything is destroyed on
exit via a trap, successful or not.

**Reaching the gateway from your own LAN.** `public_net` is a
docker-internal bridge — other machines on your real network have no
route to it. What actually makes the gateway reachable from elsewhere on
your LAN is the `ports:` publish in `docker-compose.yml`, bound to the
docker host's own interfaces (`0.0.0.0` by default, so this includes
whatever LAN IP that host has):

```sh
ssh -p 2200 equnix@<docker-host-lan-ip>       # or user 'demo' -- password demo123 (test-only)
curl http://<docker-host-lan-ip>:8090/api/v1/assigned -H "X-Session-Id: x"
```

`nftool serve` starts automatically in the gateway's entrypoint (port
8080 inside the container, published as 8090) — no `docker compose exec`
needed to start using the HTTP API; it's up as soon as the container is
healthy. `demo`/`equnix` on the gateway have passwordless `sudo` (this is
a throwaway test container, not a real deployment target — see BR-07 in
the FSD on why the real API must never be exposed like this). Both
backend-b and backend-c also get an `equnix` user for consistency, though
they're only ever reachable via the gateway's port-forwards, never
directly.

**Testing a public IP other than the gateway's own (203.0.113.10).**
`run_test.sh` only ever assigns against 203.0.113.10 because that's the
one IP this compose file actually aliases on the gateway's `eth0`. Assign
against any *other* address in `203.0.113.0/28` and nftool will accept
it happily (validation only checks it's a valid IP) and render correct
DNAT/firewall rules — but nothing will ever answer for that IP, because
nftool deliberately never touches interface addressing (BR-08). In a
real deployment that's fine: the upstream router that's been routed the
IP block delivers those packets to the gateway's one real interface, and
nftool's rules take it from there. This single-bridge demo has no such
router, so there's no path for a packet addressed to, say, `203.0.113.12`
to arrive at all until *something* makes it arrive. For quick testing,
alias it directly (test-only, not what a real deployment would do):

```sh
./add-public-ip.sh 203.0.113.12
docker compose exec gateway nftool assign-host-passthru --public-ip 203.0.113.12 --local-ip 10.10.10.12
curl http://203.0.113.12/   # -> backend-c
```
