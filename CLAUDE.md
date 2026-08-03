# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

purwabaya: public-IP NAT + per-public-IP firewall gateway on Linux nftables. CLI +
HTTP JSON API for an external orchestrator ("Caraka Cloud"). Zero external Go
deps (pure stdlib), module `equnix.asia/purwabaya`, Go 1.25+.

## Commands

```sh
make build       # -> ./purwabaya
make test        # unit-level, skips anything needing root
make test-root   # full suite incl. real-kernel integration tests (sudo)
make smoke       # end-to-end acceptance test (build + scripts/smoke_test.sh, sudo)
make vet
make docs        # regen docs/*.md from Go doc comments (scripts/gen_docs.sh)
```

Single test: `go test ./internal/nftx/... -run TestName -v` (add `sudo` for
anything touching the real kernel, e.g. everything in
`internal/manager/manager_integration_test.go`).

Docker e2e (3-container real NAT/firewall demo, separate from `make smoke`):
```sh
cd test/docker && sudo bash run_test.sh
```
`docker-compose.yml`'s `parent: wlp1s0` / `subnet: 192.168.1.0/24` are
host-specific — edit to match whatever LAN you're running on before use.

## Architecture — read this before touching internal/nftx or internal/manager

**There is no database.** The live kernel `nf_tables` ruleset is the only
state. Every mutation:

```
Caller (CLI or HTTP) -> Manager (validation, cascade/redundancy rules)
                       -> nftx.LoadState()   (nft -j list table, decode rule comments)
                       -> mutate in-memory State
                       -> nftx.Render()      (build the FULL desired nft(8) script)
                       -> nftx.Apply()       (nft -f -, atomic reload)
```

Nothing talks to netlink directly — all kernel interaction goes through the
`nft` binary (`nft -j list table` to read, `nft -c -f` to syntax-check, `nft -f
-` to apply, `nft list table` for raw backup snapshots). This is a deliberate
rejection of `github.com/google/nftables`; do not reintroduce a netlink
dependency.

Per-rule metadata (ID, type, proto, created-at) that can't be recovered from
the rule's own match/verdict expressions is packed into the rule's `comment`
field as `key=value;...` (not JSON — the kernel caps comments at 128 bytes).
Encode/decode lives in `internal/nftx/comment.go`. IDs are `int32`, a plain
auto-increment with no clock/DB involved: `nftx.NextID` scans the current
max ID across loaded Assignments+ACL and returns one past it.

Package responsibilities:
- `internal/model` — `Assignment`/`ACLEntry`/enum types shared everywhere.
- `internal/nftx` — the render/load/apply engine (see
  [internal/nftx](internal/nftx), [docs/nftx.md](docs/nftx.md)). This is the
  only package that shells out to `nft`.
- `internal/manager` — validation, cascade rules (deassigning the last
  mapping on a public IP tears down that IP's whole managed state; siblings
  don't), dry-run/backup orchestration around `nftx`. `manager_integration_test.go`
  drives the real kernel, needs root.
- `internal/httpapi` — HTTP handlers + `sessionMiddleware` (presence-only
  `X-Session-Id` check, not auth) + `loggingMiddleware` (audit trail).
- `internal/replication` — forwards mutations to peer "mainwall" nodes,
  `X-Assigned-Id`/`X-Replicated-From` headers keep IDs in sync and prevent
  replica double-forwarding.
- `internal/auditlog` — `--log-file`/`$PURWABAYA_LOG_FILE` sink.
- `internal/counter` — background daemon (`serve` only, opt out with
  `--no-counters`) that polls per-IP nftables counters on `--counter-interval`
  (default 60s) and writes them as JSONL to the fixed
  `counter.DefaultOutputPath` (`/var/log/purwabaya/counters.json`), and/or
  pushes them to InfluxDB line protocol via `--influxdb URL`.
- `cmd/purwabaya` — CLI entrypoint, one subcommand per HTTP endpoint.

### nftables layout (see internal/nftx/render.go for exact rule text)

```
table ip purwabaya_nat {
    chain prerouting  { type nat hook prerouting  priority -100; }  # DNAT
    chain postrouting { type nat hook postrouting priority  100; }  # SNAT
}
table ip purwabaya_filter {
    set managed_ips { type ipv4_addr; }
    chain inbound {
        type filter hook prerouting priority -110;   # BEFORE dstnat (-100)
        ip daddr @managed_ips drop                   # final, silent
    }
}
```
Filter chain priority `-110` is load-bearing: it must run before DNAT's
`-100` so allow/drop decisions see the real public IP, not the post-NAT local
address. `flush table` does NOT clear nftables **sets** — set contents need an
explicit `flush set`, already handled in `render.go`; don't regress this.

### Dry-run / diff / backup contract

Every mutating `Manager` method takes a trailing `dryRun bool` and returns an
extra `dryRunPath string`. Dry-run never calls `nftx.Apply`: it renders the
would-be script, `nft -c -f` syntax-checks it, prepends a unified diff against
the current live ruleset as `#`-comments (safe since nft comments run to
end-of-line), and writes it to a temp `.conf` — nothing touches the kernel.
Every real (non-dry-run) apply snapshots the current live ruleset (`nft list
table`, verbatim, not a re-render) to `--backup-dir`/`$PURWABAYA_BACKUP_DIR`
(default `/var/backups/purwabaya`) *before* applying; if the backup fails, the
apply is refused. Preserve this ordering when touching `manager.go`'s `save()`.

### Known, deliberate constraints (don't try to "fix" these)

- One public IP is either host-dedicated (block/passthru) *or* a set of port
  assignments — never both.
- IPv4 only. No reboot persistence (purwabaya doesn't manage `/etc/nftables.conf`
  itself — that's the caller's init system's job).
- `X-Session-Id` is presence-only audit metadata, not authentication — the API
  must only ever be reachable from a private network segment. Don't add
  identity verification here; that belongs in a layer in front of this API.
- By default, a public IP is never assigned as an interface alias by
  purwabaya logic (BR-08) — routing the block to the gateway's interface is
  normally the upstream router's job (proxy ARP or equivalent), out of
  scope. This is opt-in, not absolute: pass `--wan-iface <name>` (or
  `auto`, or `$PURWABAYA_WAN_IFACE`) to have assign/deassign also run `ip
  addr add`/`del` on that interface via `internal/ipalias`, for
  deployments where router-side proxy ARP isn't available or reliable.
  Left unset (the default), behavior is unchanged: purwabaya never touches
  interfaces. (The Docker e2e test's gateway IP is aliased via ipvlan only
  because that's how ipvlan attaches an address at all, not because
  purwabaya did it — see the "Docker end-to-end test" section of
  README.md for why proxy ARP without any aliasing doesn't work inside
  this container sandbox, and why that's a sandbox limitation, not
  purwabaya's.)

## Git

Never add a `Co-Authored-By` trailer to commits in this repo.
