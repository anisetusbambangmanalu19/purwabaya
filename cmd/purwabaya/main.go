// Command purwabaya is the CLI + HTTP gateway entrypoint for purwabaya: public-IP
// NAT and per-public-IP firewall policy on top of nftables. Every
// subcommand maps 1:1 to a Manager function and prints JSON to stdout, so
// it's directly usable for manual testing even with the HTTP layer
// running (checklist step 10).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"equnix.asia/purwabaya/internal/arpproxy"
	"equnix.asia/purwabaya/internal/auditlog"
	"equnix.asia/purwabaya/internal/billing"
	"equnix.asia/purwabaya/internal/counter"
	"equnix.asia/purwabaya/internal/httpapi"
	"equnix.asia/purwabaya/internal/manager"
	"equnix.asia/purwabaya/internal/model"
	"equnix.asia/purwabaya/internal/nftx"
	"equnix.asia/purwabaya/internal/pipelog"
	"equnix.asia/purwabaya/internal/replication"
	"equnix.asia/purwabaya/internal/sessionauth"
)

// extractFlag pulls `--name value` (or `--name=value`) out of args and
// returns the remaining args with it removed. Used for flags that apply
// to every subcommand (--log-file, --backup-dir) and so aren't part of
// any individual FlagSet. Falls back to envVar, then "".
func extractFlag(args []string, name, envVar string) (value string, rest []string) {
	rest = args
	for i, a := range args {
		if a == "--"+name && i+1 < len(args) {
			return args[i+1], append(append([]string{}, args[:i]...), args[i+2:]...)
		}
		if v, ok := strings.CutPrefix(a, "--"+name+"="); ok {
			return v, append(append([]string{}, args[:i]...), args[i+1:]...)
		}
	}
	return os.Getenv(envVar), rest
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	logFile, args := extractFlag(os.Args[2:], "log-file", "PURWABAYA_LOG_FILE")
	backupDir, args := extractFlag(args, "backup-dir", "PURWABAYA_BACKUP_DIR")

	logger, closer, err := auditlog.Open(logFile)
	if err != nil {
		printErr(err)
		os.Exit(1)
	}
	defer closer.Close()

	mgr := manager.New()
	if backupDir != "" {
		mgr.SetBackupDir(backupDir)
	}
	start := time.Now()

	switch cmd {
	case "assign-host-block":
		err = cmdAssignHostBlock(mgr, args)
	case "assign-host-passthru":
		err = cmdAssignHostPassthru(mgr, args)
	case "assign-port":
		err = cmdAssignPort(mgr, args)
	case "deassign":
		err = cmdDeassign(mgr, args)
	case "whitelist":
		err = cmdWhitelist(mgr, args)
	case "blacklist":
		err = cmdBlacklist(mgr, args)
	case "firewall-list":
		err = cmdFirewallList(mgr, args)
	case "assigned":
		err = cmdAssigned(mgr, args)
	case "rate-limit":
		err = cmdRateLimit(mgr, args)
	case "logging":
		err = cmdLogging(mgr, args)
	case "serve":
		err = cmdServe(mgr, args, logger)
	case "session-pubkey":
		err = cmdSessionPubKey(args)
	case "-h", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		os.Exit(2)
	}

	if cmd != "serve" {
		logger.Printf("cmd=%s args=%v duration=%s err=%v", cmd, args, time.Since(start), err)
	}

	if err != nil {
		printErr(err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `purwabaya - public-IP NAT & per-IP firewall gateway on nftables

Usage: purwabaya <command> [flags]

--log-file path (usable with any command, or $PURWABAYA_LOG_FILE) sends the
audit log (every command/HTTP call, with session id and outcome — brief
§9) to a file instead of stderr.

--backup-dir path (usable with any command, or $PURWABAYA_BACKUP_DIR;
default /var/backups/purwabaya) is where every real (non-dry-run) apply
snapshots the current live ruleset to before making any change. If the
snapshot fails, the apply is refused rather than proceeding unbacked-up.

Commands (mutating ones take --dry-run: write & syntax-check the would-be
nft(8) script to a temp .conf for review, without touching the live ruleset):
  assign-host-block     --public-ip IP --local-ip IP [--user-id N] [--dry-run]
  assign-host-passthru  --public-ip IP --local-ip IP [--user-id N] [--dry-run]
  assign-port           --public-ip IP --public-port N --local-ip IP --local-port N --proto tcp|udp|icmp|any [--user-id N] [--dry-run]
  deassign               --sequence N [--dry-run]
  whitelist              --public-ip IP [--source-ip IP] [--port N] [--force] [--dry-run]
  blacklist              --public-ip IP [--source-ip IP] [--port N] [--force] [--dry-run]
  firewall-list          --public-ip IP
  assigned
  rate-limit             --public-ip IP --rate N --burst N [--dry-run]
  logging                --public-ip IP --enabled true|false [--dry-run]
  serve                  [--addr :8080] [--replicas host1,host2] [--mode eventual|strict] [--node-id N]
                         [--counter-interval 60s]
                         [--checkpoint-path /mnt/nvme/billing/checkpoint.gob] [--checkpoint-interval 1m]
                         [--checkpoint-tcp-addr host:port]
                         [--session-key-path /var/lib/purwabaya/session.pem]
                         [--arp-proxy-iface eth0] [--arp-proxy-interval 30s]
                         [--pipe-snapshot-path /mnt/nvme/pipelog/snapshot.gob] [--pipe-snapshot-interval 60s]
                         [--pipe-transaction-path /mnt/nvme/pipelog/transactions.gob]
  session-pubkey         [--session-key-path /var/lib/purwabaya/session.pem]

session-pubkey reads the RSA keypair already at --session-key-path and
prints its public key as raw PEM to stdout (errors if the file doesn't
exist yet — see internal/sessionauth), ready to embed in a client binary
or read with any standard tool that parses PEM, e.g. openssl rsa -in
<path> -pubout.
`)
}

func printJSON(v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		printErr(err)
		os.Exit(1)
	}
	fmt.Println(string(b))
}

func printErr(err error) {
	if ae, ok := err.(*manager.AppError); ok {
		printJSON(map[string]string{"error": ae.Message, "code": string(ae.Code)})
		return
	}
	printJSON(map[string]string{"error": err.Error(), "code": "ERR_INTERNAL"})
}

// printMutationResult prints {"id": ...} for a create-style command, plus
// dry-run fields when dryRunPath is set (nothing was applied — id is only
// what *would* be assigned).
func printMutationResult(id int32, dryRunPath string) {
	out := map[string]any{"id": id}
	if dryRunPath != "" {
		out["dry_run"] = true
		out["dry_run_path"] = dryRunPath
	}
	printJSON(out)
}

func printStatusResult(dryRunPath string, extra map[string]any) {
	out := map[string]any{"status": "ok"}
	maps.Copy(out, extra)
	if dryRunPath != "" {
		out["dry_run"] = true
		out["dry_run_path"] = dryRunPath
	}
	printJSON(out)
}

func cmdAssignHostBlock(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("assign-host-block", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	localIP := fs.String("local-ip", "", "local IP")
	userID := fs.Int("user-id", 0, "user ID (dev plan §2.1)")
	dryRun := fs.Bool("dry-run", false, "write & check the script, don't apply")
	fs.Parse(args)

	id, dryRunPath, err := m.AssignHostBlock(*publicIP, *localIP, int32(*userID), *dryRun)
	if err != nil {
		return err
	}
	printMutationResult(id, dryRunPath)
	return nil
}

func cmdAssignHostPassthru(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("assign-host-passthru", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	localIP := fs.String("local-ip", "", "local IP")
	userID := fs.Int("user-id", 0, "user ID (dev plan §2.1)")
	dryRun := fs.Bool("dry-run", false, "write & check the script, don't apply")
	fs.Parse(args)

	id, dryRunPath, err := m.AssignHostPassthru(*publicIP, *localIP, int32(*userID), *dryRun)
	if err != nil {
		return err
	}
	printMutationResult(id, dryRunPath)
	return nil
}

func cmdAssignPort(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("assign-port", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	publicPort := fs.Int("public-port", 0, "public port (0 for icmp/any)")
	localIP := fs.String("local-ip", "", "local IP")
	localPort := fs.Int("local-port", 0, "local port (0 for icmp/any)")
	proto := fs.String("proto", "tcp", "tcp|udp|icmp|any")
	userID := fs.Int("user-id", 0, "user ID (dev plan §2.1)")
	dryRun := fs.Bool("dry-run", false, "write & check the script, don't apply")
	fs.Parse(args)

	id, dryRunPath, err := m.AssignPort(*publicIP, *publicPort, *localIP, *localPort, *proto, int32(*userID), *dryRun)
	if err != nil {
		return err
	}
	printMutationResult(id, dryRunPath)
	return nil
}

func cmdDeassign(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("deassign", flag.ExitOnError)
	sequence := fs.Int("sequence", 0, "assignment sequence (same value the HTTP API calls sequence)")
	dryRun := fs.Bool("dry-run", false, "write & check the script, don't apply")
	fs.Parse(args)

	cascaded, dryRunPath, err := m.Deassign(int32(*sequence), *dryRun)
	if err != nil {
		return err
	}
	printStatusResult(dryRunPath, map[string]any{"cascaded": cascaded})
	return nil
}

func cmdWhitelist(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("whitelist", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	sourceIP := fs.String("source-ip", "", "source IP (empty = any)")
	port := fs.Int("port", 0, "port (0 = all ports)")
	force := fs.Bool("force", false, "override redundancy check")
	dryRun := fs.Bool("dry-run", false, "write & check the script, don't apply")
	fs.Parse(args)

	id, dryRunPath, err := m.Whitelist(*publicIP, *sourceIP, *port, *force, *dryRun)
	if err != nil {
		return err
	}
	printMutationResult(id, dryRunPath)
	return nil
}

func cmdBlacklist(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("blacklist", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	sourceIP := fs.String("source-ip", "", "source IP (empty = any)")
	port := fs.Int("port", 0, "port (0 = all ports)")
	force := fs.Bool("force", false, "override redundancy check")
	dryRun := fs.Bool("dry-run", false, "write & check the script, don't apply")
	fs.Parse(args)

	id, dryRunPath, err := m.Blacklist(*publicIP, *sourceIP, *port, *force, *dryRun)
	if err != nil {
		return err
	}
	printMutationResult(id, dryRunPath)
	return nil
}

func cmdFirewallList(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("firewall-list", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	fs.Parse(args)

	entries, err := m.GetFirewallList(*publicIP)
	if err != nil {
		return err
	}
	printJSON(entries)
	return nil
}

func cmdAssigned(m *manager.Manager, args []string) error {
	summaries, err := m.GetAssignedIPs()
	if err != nil {
		return err
	}
	printJSON(summaries)
	return nil
}

// cmdSessionPubKey prints the RSA public key derived from
// --session-key-path, ready to paste into a client binary's source for
// embedding. Reads the key file directly (sessionauth.LoadKeyPair) — it
// doesn't generate one if missing, that's LoadOrGenerateKeyPair's job
// (see internal/sessionauth). No JSON wrapper, so it's directly
// redirectable to a file (`purwabaya session-pubkey > pub.pem`).
func cmdSessionPubKey(args []string) error {
	fs := flag.NewFlagSet("session-pubkey", flag.ExitOnError)
	keyPath := fs.String("session-key-path", sessionauth.DefaultKeyPath, "RSA keypair file to read (same path serve was given via --session-key-path)")
	fs.Parse(args)

	key, err := sessionauth.LoadKeyPair(*keyPath)
	if err != nil {
		return fmt.Errorf("session-pubkey: %w", err)
	}
	pemStr, err := key.PublicKeyPEM()
	if err != nil {
		return fmt.Errorf("session-pubkey: %w", err)
	}
	fmt.Print(pemStr)
	return nil
}

func cmdRateLimit(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("rate-limit", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	rate := fs.Int("rate", 0, "packets per second")
	burst := fs.Int("burst", 0, "burst packets")
	dryRun := fs.Bool("dry-run", false, "write & check the script, don't apply")
	fs.Parse(args)

	dryRunPath, err := m.SetRateLimit(*publicIP, *rate, *burst, *dryRun)
	if err != nil {
		return err
	}
	printStatusResult(dryRunPath, nil)
	return nil
}

func cmdLogging(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("logging", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	enabled := fs.Bool("enabled", false, "enable/disable logging")
	dryRun := fs.Bool("dry-run", false, "write & check the script, don't apply")
	fs.Parse(args)

	dryRunPath, err := m.EnableLogging(*publicIP, *enabled, *dryRun)
	if err != nil {
		return err
	}
	printStatusResult(dryRunPath, nil)
	return nil
}

func cmdServe(m *manager.Manager, args []string, logger *log.Logger) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", ":8080", "listen address")
	replicas := fs.String("replicas", "", "comma-separated replica base URLs")
	mode := fs.String("mode", "eventual", "replication mode: eventual|strict")
	nodeID := fs.String("node-id", "1", "this node's identifier (X-Replicated-From, and billing's numbered NodeID — must parse as int32)")
	counterInterval := fs.Duration("counter-interval", counter.DefaultInterval, "counter polling interval")
	checkpointPath := fs.String("checkpoint-path", billing.DefaultCheckpointPath, "billing checkpoint file path")
	checkpointInterval := fs.Duration("checkpoint-interval", billing.DefaultCheckpointInterval, "billing checkpoint interval")
	checkpointTCPAddr := fs.String("checkpoint-tcp-addr", billing.DefaultPushTCPAddr, "Caraka Cloud raw TCP checkpoint ingest address (empty disables the push)")
	sessionKeyPath := fs.String("session-key-path", sessionauth.DefaultKeyPath, "RSA keypair file for session auth (loaded/generated unconditionally; only enforced when $PURWABAYA_SESSION_AUTH is set)")
	arpProxyIface := fs.String("arp-proxy-iface", "", "interface to answer ARP on for managed public IPs (empty disables, requires CAP_NET_RAW)")
	arpProxyInterval := fs.Duration("arp-proxy-interval", arpproxy.DefaultInterval, "arp proxy resync interval")
	pipeSnapshotPath := fs.String("pipe-snapshot-path", pipelog.DefaultSnapshotPath, "TCP pipe live-snapshot file path")
	pipeSnapshotInterval := fs.Duration("pipe-snapshot-interval", pipelog.DefaultSnapshotInterval, "TCP pipe snapshot interval")
	pipeTransactionPath := fs.String("pipe-transaction-path", pipelog.DefaultTransactionPath, "TCP pipe finished-transaction log path")
	fs.Parse(args)

	nodeIDInt, err := strconv.ParseInt(*nodeID, 10, 32)
	if err != nil {
		return fmt.Errorf("--node-id: %w", err)
	}
	nodeIDInt32 := int32(nodeIDInt)

	// sessionKey is loaded/generated unconditionally regardless of whether
	// session auth is actually enforced — see internal/sessionauth's
	// package doc comment and CLAUDE.md's sessionauth section.
	sessionKey, err := sessionauth.LoadOrGenerateKeyPair(*sessionKeyPath)
	if err != nil {
		return fmt.Errorf("session key: %w", err)
	}
	sessionStore := sessionauth.NewStore(sessionauth.DefaultTimeout)
	// Session auth defaults ON — set $PURWABAYA_SESSION_AUTH to "0", "false",
	// "off" or "no" to disable it. This is a deliberate deviation from the
	// package's original off-by-default posture, changed at explicit
	// request; any other/unset value (including "1", "true", or empty)
	// keeps it enabled.
	sessionAuthEnabled := true
	switch strings.ToLower(os.Getenv("PURWABAYA_SESSION_AUTH")) {
	case "0", "false", "off", "no":
		sessionAuthEnabled = false
	}

	logger.Printf("serve flags: addr=%s replicas=%s mode=%s node-id=%s counter-interval=%s "+
		"checkpoint-path=%s checkpoint-interval=%s checkpoint-tcp-addr=%s "+
		"session-key-path=%s arp-proxy-iface=%s arp-proxy-interval=%s pipe-snapshot-path=%s "+
		"pipe-snapshot-interval=%s pipe-transaction-path=%s session-auth-enabled=%v",
		*addr, *replicas, *mode, *nodeID, *counterInterval,
		*checkpointPath, *checkpointInterval, *checkpointTCPAddr,
		*sessionKeyPath, *arpProxyIface, *arpProxyInterval, *pipeSnapshotPath,
		*pipeSnapshotInterval, *pipeTransactionPath, sessionAuthEnabled)

	var peers []string
	if *replicas != "" {
		peers = strings.Split(*replicas, ",")
	}

	repl := replication.New(replication.Config{
		Peers:  peers,
		Mode:   replication.Mode(*mode),
		NodeID: *nodeID,
	})

	// Catch up every configured peer on state that already existed before
	// it joined (or before --replicas was even set) — Push/Resync only
	// ever cover mutations going forward, never a backfill. Runs every
	// startup, not just "the first time"; safe to repeat because it's
	// idempotent (an entry the peer already has just 409s). Backgrounded
	// so an unreachable replica at boot never delays this node's own
	// startup or its ability to serve real traffic.
	go bootstrapReplicas(m, repl, peers, logger)

	// Counter collector always runs — no opt-out, it's the source of the
	// per-IP ingress counters.json that downstream tooling depends on.
	coll := counter.New(counter.Config{
		Interval:   *counterInterval,
		OutputPath: counter.DefaultOutputPath,
	}, logger)
	coll.Start()

	// Start ARP proxy unless no interface was given (opt-in: needs
	// CAP_NET_RAW and a real public-facing interface, not every
	// deployment has one to hand it).
	var arpProxy *arpproxy.Proxy
	if *arpProxyIface != "" {
		var err error
		arpProxy, err = arpproxy.New(arpproxy.Config{
			Iface:    *arpProxyIface,
			Interval: *arpProxyInterval,
		}, logger)
		if err != nil {
			return err
		}
		if err := arpProxy.Start(); err != nil {
			return err
		}
	}

	// Restore the billing ledger before the HTTP server starts accepting
	// traffic (dev plan §3.4), then start its periodic checkpoint loop. A
	// failed restore (corrupt/unreadable checkpoint) is logged, not fatal —
	// the checkpoint is a safety net, not the source of truth, so it must
	// never block purwabaya's primary NAT/firewall function from starting.
	// Opening the (append-only) checkpoint log is the same posture: if it
	// fails, checkpointing is just disabled rather than failing startup.
	billingCounter := billing.New(nodeIDInt32)
	if err := billingCounter.Restore(*checkpointPath); err != nil {
		logger.Printf("billing checkpoint restore failed, starting with an empty ledger: %v", err)
	}

	// checkpointTCP is nil (push disabled) when --checkpoint-tcp-addr is
	// empty — see billing.Counter.StartCheckpointLoop's doc comment.
	var checkpointTCP *billing.PushConn
	if *checkpointTCPAddr != "" {
		checkpointTCP = billing.NewPushConn(*checkpointTCPAddr, nodeIDInt32)
	}

	var stopCheckpointLoop func()
	checkpointLog, err := billing.OpenCheckpointLog(*checkpointPath)
	if err != nil {
		logger.Printf("billing checkpoint log open failed, checkpointing disabled: %v", err)
	} else {
		stopCheckpointLoop = billingCounter.StartCheckpointLoop(*checkpointInterval, checkpointLog, checkpointTCP)
	}

	// TCP pipe logging (snapshot of live pipes + append-only log of
	// finished ones, see internal/pipelog) — tracks connections through
	// managed public IPs via the syn/fin log rules internal/nftx adds
	// alongside every assignment, tailed here via journalctl. The
	// snapshot restore is a safety net (non-fatal, same posture as the
	// billing checkpoint); the transaction log is meant to never lose an
	// entry, so failing to open it is fatal rather than silently
	// dropping every finished pipe from here on.
	pipeTracker := pipelog.New()
	if err := pipeTracker.Restore(*pipeSnapshotPath); err != nil {
		logger.Printf("pipelog snapshot restore failed, starting with an empty live set: %v", err)
	}
	stopPipeSnapshotLoop := pipeTracker.StartSnapshotLoop(*pipeSnapshotInterval, *pipeSnapshotPath)
	pipeTxLog, err := pipelog.OpenTransactionLog(*pipeTransactionPath)
	if err != nil {
		return fmt.Errorf("open pipe transaction log: %w", err)
	}
	stopJournalTail, err := pipelog.StartJournalTail(pipeTracker, pipeTxLog)
	if err != nil {
		logger.Printf("pipelog journal tail failed to start, TCP pipes will not be tracked: %v", err)
	}

	srv := httpapi.New(m, repl, logger, billingCounter, *checkpointPath, checkpointLog, checkpointTCP, sessionKey, sessionStore, sessionAuthEnabled, nodeIDInt32)
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Signal handling for graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	// Start server in goroutine
	errChan := make(chan error, 1)
	go func() {
		errChan <- httpSrv.ListenAndServe()
	}()

	logger.Printf("purwabaya HTTP API listening on %s (replication mode=%s, peers=%v)", *addr, *mode, peers)

	// Wait for signal or server error
	select {
	case sig := <-sigChan:
		logger.Printf("received signal %v, shutting down...", sig)
	case err := <-errChan:
		if err != http.ErrServerClosed {
			return err
		}
	}

	// Snapshot the live ruleset on the way out, same as every mutating
	// apply already does before it touches the kernel — this one is
	// purely a safety net for whatever's live at shutdown, nftables
	// itself is untouched by any of this (rules stay loaded in the
	// kernel regardless of this process exiting).
	if path, err := nftx.Backup(m.BackupDir()); err != nil {
		logger.Printf("shutdown backup failed: %v", err)
	} else {
		logger.Printf("shutdown backup written to %s", path)
	}

	// Graceful shutdown with timeout
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := httpSrv.Shutdown(ctx); err != nil {
		logger.Printf("HTTP server shutdown error: %v", err)
	}

	coll.Stop()
	if arpProxy != nil {
		arpProxy.Stop()
	}
	if stopCheckpointLoop != nil {
		stopCheckpointLoop()
	}
	if checkpointLog != nil {
		if err := checkpointLog.Close(); err != nil {
			logger.Printf("billing checkpoint log close error: %v", err)
		}
	}
	if checkpointTCP != nil {
		if err := checkpointTCP.Close(); err != nil {
			logger.Printf("billing checkpoint tcp push close error: %v", err)
		}
	}
	stopPipeSnapshotLoop()
	if stopJournalTail != nil {
		stopJournalTail()
	}
	if err := pipeTxLog.Close(); err != nil {
		logger.Printf("pipe transaction log close error: %v", err)
	}

	logger.Printf("shutdown complete")
	return nil
}

// bootstrapSessionID marks every operation bootstrapReplicas sends so a
// replica's own audit log can tell these apart from real caller-driven
// mutations.
const bootstrapSessionID = "bootstrap-replay"

// bootstrapReplicas replays this node's entire current state (every
// assignment, its ACL entries, its rate-limit/logging settings) to every
// configured peer, so a replica that's joining late — or was never
// caught up because it wasn't configured as a peer yet when past
// mutations happened — ends up consistent without any manual step.
// Push/Resync only ever cover mutations going forward; this is the
// backfill neither of them does (see Resync's own doc comment).
//
// Runs every time serve starts with --replicas set, not just "the first
// time" — there's no persistent bookkeeping of "have I bootstrapped this
// peer before". That's safe because it's idempotent: replaying something
// a peer already has just gets a 409 (ErrConflict), which is treated as
// "already caught up", not a failure. Anything else is logged and
// skipped — this is a best-effort catch-up, never something that should
// block serve from starting or from serving real traffic.
//
// Additive only: this never deletes anything a peer has that the primary
// doesn't (same scope limit Resync already documents — a replica that's
// diverged enough to have stale extra state should be rebuilt, not
// reconciled here).
func bootstrapReplicas(m *manager.Manager, repl replication.Replicator, peers []string, logger *log.Logger) {
	if len(peers) == 0 {
		return
	}
	summaries, err := m.GetAssignedIPs()
	if err != nil {
		logger.Printf("bootstrap: list assigned IPs: %v", err)
		return
	}

	for _, sum := range summaries {
		var ops []replication.Operation

		for _, a := range sum.Assignments {
			path, body := assignOperationFor(a)
			if path == "" {
				logger.Printf("bootstrap: unknown assignment type %q for id %d, skipping", a.Type, a.ID)
				continue
			}
			ops = append(ops, replication.Operation{
				Method: "POST", Path: path, Body: body,
				SessionID: bootstrapSessionID, AssignedID: a.ID,
			})
		}

		acl, err := m.GetFirewallList(sum.PublicIP)
		if err != nil {
			logger.Printf("bootstrap: list firewall for %s: %v", sum.PublicIP, err)
		}
		for _, e := range acl {
			if e.AutoCreated {
				// Regenerated as a side effect of its parent assignment
				// (same as Render already excludes these), not
				// independently replayable.
				continue
			}
			path, body := aclOperationFor(e)
			ops = append(ops, replication.Operation{
				Method: "POST", Path: path, Body: body,
				SessionID: bootstrapSessionID, AssignedID: e.ID,
			})
		}

		if sum.Settings.RateLimitPPS > 0 || sum.Settings.RateBurst > 0 {
			body, _ := json.Marshal(map[string]any{
				"public_ip": sum.PublicIP, "rate": sum.Settings.RateLimitPPS, "burst": sum.Settings.RateBurst,
			})
			ops = append(ops, replication.Operation{Method: "POST", Path: "/api/v1/rate-limit", Body: body, SessionID: bootstrapSessionID})
		}
		if sum.Settings.LoggingOn {
			body, _ := json.Marshal(map[string]any{"public_ip": sum.PublicIP, "enabled": true})
			ops = append(ops, replication.Operation{Method: "POST", Path: "/api/v1/logging", Body: body, SessionID: bootstrapSessionID})
		}

		for _, peer := range peers {
			for _, op := range ops {
				status, err := repl.SendOnce(peer, op)
				switch {
				case err != nil:
					logger.Printf("bootstrap: %s %s -> %s: %v", op.Method, op.Path, peer, err)
				case status == http.StatusConflict:
					// Already caught up — expected on every restart after
					// the first successful bootstrap.
				case status >= 300:
					logger.Printf("bootstrap: %s %s -> %s: status %d", op.Method, op.Path, peer, status)
				}
			}
		}
	}
}

// assignOperationFor builds the request body an assign endpoint expects
// for an already-existing Assignment, so it can be replayed verbatim to a
// peer (see assignRequest in internal/httpapi/server.go — field names
// must match). Returns path == "" for any model.AssignmentType it doesn't
// recognize (defensive — every value the type can currently hold is
// handled below, but callers must still check rather than assume a
// non-empty path, since nothing statically guarantees this switch stays
// exhaustive as the type evolves).
func assignOperationFor(a model.Assignment) (path string, body []byte) {
	req := map[string]any{
		"public_ip": a.PublicIP,
		"local_ip":  a.LocalIP,
		"user_id":   a.UserID,
	}
	switch a.Type {
	case model.TypeHostBlock:
		path = "/api/v1/assign/host-block"
	case model.TypeHostPassthru:
		path = "/api/v1/assign/host-passthru"
	case model.TypePort:
		path = "/api/v1/assign/port"
		req["public_port"] = a.PublicPort
		req["local_port"] = a.LocalPort
		req["proto"] = a.Proto
	default:
		return "", nil
	}
	body, _ = json.Marshal(req)
	return path, body
}

// aclOperationFor builds the request body a firewall endpoint expects for
// an already-existing ACLEntry (see aclRequest in
// internal/httpapi/server.go). force is always true — the redundancy
// checks (e.g. "IP is already open by default") only make sense for a
// brand-new mutation, not a faithful replay of state that already passed
// them once on the primary.
func aclOperationFor(e model.ACLEntry) (path string, body []byte) {
	if e.Action == model.ACLWhitelist {
		path = "/api/v1/firewall/whitelist"
	} else {
		path = "/api/v1/firewall/blacklist"
	}
	body, _ = json.Marshal(map[string]any{
		"public_ip": e.PublicIP,
		"source_ip": e.SourceIP,
		"port":      e.Port,
		"force":     true,
	})
	return path, body
}
