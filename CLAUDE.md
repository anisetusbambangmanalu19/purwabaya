# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

purwabaya: public-IP NAT + per-public-IP firewall gateway on Linux nftables. CLI +
HTTP JSON API for an external orchestrator ("Caraka Cloud"), plus an optional
desktop GUI (`cmd/purwabaya-gui`). The root module (`equnix.asia/purwabaya`)
is zero external Go deps (pure stdlib), Go 1.25+; `cmd/purwabaya-gui` is
a deliberate, isolated exception — see its own section below.

## Commands

```sh
make build       # -> ./purwabaya
make build-gui   # -> ./purwabaya-gui (see "cmd/purwabaya-gui" below)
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
                       -> nftx.LoadHandles() (rule handles, for anchoring inserts/deletes)
                       -> nftx/incremental.go (build a SMALL add/insert/delete script
                                                for just this one mutation)
                       -> nftx.Apply()       (nft -f -, atomic reload)
```

Mutations are incremental, not a full-table rebuild — there used to be a
`nftx.Render()` that flushed and re-rendered both tables from scratch on
every mutation; it's gone, replaced entirely by `nftx/incremental.go`'s
small targeted scripts. Its shared rule-text builders
(`ingressCounterRuleText`, `dnatRule`, etc., still in `render.go`) are the
one thing that survived — `incremental.go` calls the same functions so
both would-have produced byte-for-byte identical rule text.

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
- `internal/httpapi` — HTTP handlers + `sessionMiddleware` (required +
  real encrypted-session auth by default; downgraded to a no-op
  passthrough — `X-Session-Id` not required or checked — only when
  `$PURWABAYA_SESSION_AUTH` is explicitly set to `0`/`false`/`off`/`no`,
  see `internal/sessionauth`) + `loggingMiddleware` (audit trail).
- `internal/sessionauth` — `serve` loads an RSA-2048 keypair from
  `--session-key-path` (default `/var/lib/purwabaya/session.pem`) on
  every startup, unconditionally, generating and saving a fresh one the
  first time and reusing it on later restarts (`LoadOrGenerateKeyPair`,
  PKCS#1 PEM, `0600`). Backs client session auth (on by default; set
  `$PURWABAYA_SESSION_AUTH` to `0`/`false`/`off`/`no` to disable — a
  deliberate default-on flip from this feature's original opt-in/off-by-
  default posture, changed at explicit request): a client encrypts its own
  chosen session id with the public key (RSA-OAEP/SHA-256 — fetch it via
  `purwabaya session-pubkey` (reads `--session-key-path` directly, no
  running serve process needed) or any standard tool that reads PEM, e.g.
  `openssl rsa -in /var/lib/purwabaya/session.pem -pubout`; there is
  deliberately no HTTP endpoint serving it) and POSTs it
  to `/session`, then presents that same plaintext id via `X-Session-Id`
  on every later request. Sessions are tracked in an in-memory `Store`
  with a 3-minute sliding idle timeout — multiple sessions can be valid
  concurrently, there is no single global session. (Billing checkpoint
  pushes to Caraka Cloud are plain, unencrypted raw gob bytes — an
  encryption scheme reusing this keypair was tried and deliberately
  removed; don't reintroduce it without being asked.)
- `internal/replication` — forwards mutations to peer "mainwall" nodes,
  `X-Assigned-Id`/`X-Replicated-From` headers keep IDs in sync and prevent
  replica double-forwarding.
- `internal/auditlog` — `--log-file`/`$PURWABAYA_LOG_FILE` sink.
- `internal/counter` — background daemon (`serve` only, always on, no
  opt-out) that polls per-IP nftables counters on `--counter-interval`
  (default 60s) and writes them as JSONL to the fixed
  `counter.DefaultOutputPath` (`/var/log/purwabaya/counters.json`). These
  are the ingress counters — unrelated to `internal/billing`'s egress
  ones, but they share the same nftables table, so `internal/billing`'s
  checkpoint tick periodically resets these too (see below); treat
  `counters.json` entries as "since the last billing checkpoint," not a
  lifetime total.
- `internal/billing` — per-user egress accounting for the external
  billing consumer ("Caraka Cloud"). `Counter.Checkpoint` runs every
  `--checkpoint-interval` (default 1m): collect fresh per-user
  `EgressRecord`s straight from `nftx.LoadState`+`nftx.LoadEgressCounters`
  (`BytesEgress` is the total across every assignment the user currently
  owns; `Assignments []AssignmentEgress{PublicIP,PublicPort}` is just the
  identity breakdown of which assignments contributed, no per-assignment
  ID or byte amount; `NodeID` is `--node-id`, default `"1"`) ->
  `nftx.ResetAllCounters` (one table-wide `nft reset counters table`,
  which also resets `internal/counter`'s unrelated ingress counters —
  accepted tradeoff, don't "fix" it back to a per-assignment reset loop)
  -> append the snapshot to an on-disk append-only gob log
  (`CheckpointLog`) -> if `--checkpoint-tcp-addr` is set, push the
  *entire* pending backlog over TCP (`PushConn.Push`) and clear the
  log only on a confirmed success response — an outbox pattern, so a
  failed push just accumulates and retries the whole backlog next tick.
  An earlier HTTP variant of this push (`internal/billing/push.go`) was
  kept dangling for a while, then deleted outright at explicit request —
  don't reintroduce an HTTP push path without being asked.
- `cmd/purwabaya` — CLI entrypoint, one subcommand per HTTP endpoint.

### cmd/purwabaya-gui

A [Fyne](https://fyne.io) desktop GUI over the assignment/ACL subset of
the HTTP API (assign/deassign, whitelist/blacklist, `/assigned`,
rate-limit, logging) — deliberately **not** billing/replication/sync,
those are Caraka Cloud's job. It is its **own Go module** (own
`go.mod`/`go.sum` at `cmd/purwabaya-gui/`), the one place in this repo a
non-stdlib dependency (Fyne, and its transitive deps) is allowed to
live, so the root module's zero-external-Go-deps rule (see "What this
is") stays true. This is why `go build ./...`/`make build`/`make
test`/`make vet` at the repo root never touch it — a nested module with
its own `go.mod` is automatically excluded from the parent module's
build, no manual exclusion needed — and why it has its own Makefile
target (`make build-gui`, using `go build -C cmd/purwabaya-gui`, not
`build`'s `CGO_ENABLED=0` static-binary style: Fyne needs cgo for
OpenGL/GLFW, and needs `pkg-config gcc libgl1-mesa-dev xorg-dev
libxkbcommon-dev libwayland-dev` installed to compile at all).

It's a pure HTTP client (`internal/client`) plus a from-scratch
RSA-OAEP/SHA-256 client-side implementation of the session bootstrap
(`internal/session`, mirroring `internal/sessionauth`'s server-side
contract exactly — same PKIX/PEM public key format, same "reuse the
encrypted ciphertext itself as X-Session-Id" scheme) — it does not, and
cannot, import any `internal/...` package from the root module (Go's
`internal` visibility rule blocks that across module boundaries even if
it wanted to).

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
address. The `managed_ips` set is created once by `Bootstrap` (idempotent
`add set`) and thereafter kept in sync incrementally — `add
element`/`delete element` per assignment in `incremental.go` — never
flushed wholesale; mutations don't touch the whole table anymore (see
"Architecture" above), so there's no full-table-flush-vs-set-contents
gotcha to worry about the way there was when `Render` still did a
flush+rebuild on every mutation.

### Dry-run / backup contract

Every mutating `Manager` method takes a trailing `dryRun bool` and returns an
extra `dryRunPath string`. Dry-run never calls `nftx.Apply`: it writes the
proposed small incremental script (see "Architecture" above) to a temp
`.conf` file behind a `#`-commented header (`nftx.WriteDryRun`), and
syntax-checks it with `nft -c -f` — nothing touches the kernel. There is no
diff against the live ruleset anymore (there used to be, back when a
mutation meant a full-table re-render worth diffing against; a small
incremental script has nothing meaningful to diff). Every real
(non-dry-run) apply snapshots the current live ruleset (`nft list table`,
verbatim, not a re-render) to `--backup-dir`/`$PURWABAYA_BACKUP_DIR`
(default `/var/backups/purwabaya`) *before* applying; if the backup fails,
the apply is refused. Preserve this ordering when touching `manager.go`'s
`applyScript()`.

### Known, deliberate constraints (don't try to "fix" these)

- One public IP is either host-dedicated (block/passthru) *or* a set of port
  assignments — never both.
- IPv4 only. No reboot persistence (purwabaya doesn't manage `/etc/nftables.conf`
  itself — that's the caller's init system's job).
- `X-Session-Id` requires real encrypted-session auth by default (see
  `internal/sessionauth` above); set `$PURWABAYA_SESSION_AUTH` to
  `0`/`false`/`off`/`no` to fall back to a no-op passthrough (no session
  mechanism, not even presence). Either way, the API must still only
  ever be reachable from a private network segment — real auth raises
  the bar against a caller *on* that segment, it is not a substitute for
  network isolation. This constraint used to be a flat "don't add
  identity verification here, X-Session-Id is always-required
  presence-only" rule; that was superseded by the opt-in real-auth
  feature, which itself was then flipped from off-by-default to
  on-by-default at explicit request — don't revert any of this back to
  always-on presence-only without being asked.
- A public IP must never be assigned as an interface alias by purwabaya logic
  (BR-08) — routing the block to the gateway's interface is the upstream
  router's job, out of scope. (The Docker e2e test's gateway IP is aliased via
  ipvlan only because that's how ipvlan attaches an address at all, not
  because purwabaya did it — see the "Docker end-to-end test" section of
  README.md for why proxy ARP without any aliasing doesn't work inside this
  container sandbox, and why that's a sandbox limitation, not purwabaya's.)

## Git

Never add a `Co-Authored-By` trailer to commits in this repo.
