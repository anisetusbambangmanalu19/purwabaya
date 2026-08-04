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
	"strings"
	"syscall"
	"time"

	"equnix.asia/purwabaya/internal/arpproxy"
	"equnix.asia/purwabaya/internal/auditlog"
	"equnix.asia/purwabaya/internal/billing"
	"equnix.asia/purwabaya/internal/counter"
	"equnix.asia/purwabaya/internal/httpapi"
	"equnix.asia/purwabaya/internal/manager"
	"equnix.asia/purwabaya/internal/nftx"
	"equnix.asia/purwabaya/internal/replication"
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
  deassign               --id ID [--dry-run]
  whitelist              --public-ip IP [--source-ip IP] [--port N] [--force] [--dry-run]
  blacklist              --public-ip IP [--source-ip IP] [--port N] [--force] [--dry-run]
  firewall-list          --public-ip IP
  assigned
  rate-limit             --public-ip IP --rate N --burst N [--dry-run]
  logging                --public-ip IP --enabled true|false [--dry-run]
  serve                  [--addr :8080] [--replicas host1,host2] [--mode eventual|strict] [--node-id name]
                         [--counter-interval 60s] [--no-counters] [--influxdb URL]
                         [--checkpoint-path /mnt/nvme/billing/checkpoint.gob] [--checkpoint-interval 60s]
                         [--arp-proxy-iface eth0] [--arp-proxy-interval 30s]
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
	id := fs.Int("id", 0, "assignment ID")
	dryRun := fs.Bool("dry-run", false, "write & check the script, don't apply")
	fs.Parse(args)

	cascaded, dryRunPath, err := m.Deassign(int32(*id), *dryRun)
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
	nodeID := fs.String("node-id", "primary", "this node's identifier (X-Replicated-From)")
	counterInterval := fs.Duration("counter-interval", counter.DefaultInterval, "counter polling interval")
	noCounters := fs.Bool("no-counters", false, "disable counter collection")
	influxURL := fs.String("influxdb", "", "InfluxDB write URL (e.g., http://localhost:8086/write?db=purwabaya)")
	checkpointPath := fs.String("checkpoint-path", billing.DefaultCheckpointPath, "billing checkpoint file path")
	checkpointInterval := fs.Duration("checkpoint-interval", billing.DefaultCheckpointInterval, "billing checkpoint interval")
	arpProxyIface := fs.String("arp-proxy-iface", "", "interface to answer ARP on for managed public IPs (empty disables, requires CAP_NET_RAW)")
	arpProxyInterval := fs.Duration("arp-proxy-interval", arpproxy.DefaultInterval, "arp proxy resync interval")
	fs.Parse(args)

	var peers []string
	if *replicas != "" {
		peers = strings.Split(*replicas, ",")
	}

	repl := replication.New(replication.Config{
		Peers:  peers,
		Mode:   replication.Mode(*mode),
		NodeID: *nodeID,
	})

	// Start counter collector unless disabled
	var coll *counter.Collector
	if !*noCounters {
		coll = counter.New(counter.Config{
			Interval:   *counterInterval,
			OutputPath: counter.DefaultOutputPath,
			InfluxURL:  *influxURL,
		}, logger)
		coll.Start()
	}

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
	billingCounter := billing.New()
	if err := billingCounter.Restore(*checkpointPath); err != nil {
		logger.Printf("billing checkpoint restore failed, starting with an empty ledger: %v", err)
	}
	stopCheckpointLoop := billingCounter.StartCheckpointLoop(*checkpointInterval, *checkpointPath)
	stopEgressCollectLoop := billingCounter.StartEgressCollectLoop(*counterInterval)

	srv := httpapi.New(m, repl, logger, billingCounter, *checkpointPath)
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

	// Stop counter collector (if running)
	if coll != nil {
		coll.Stop()
	}
	if arpProxy != nil {
		arpProxy.Stop()
	}
	stopCheckpointLoop()
	stopEgressCollectLoop()

	logger.Printf("shutdown complete")
	return nil
}
