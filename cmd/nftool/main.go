// Command nftool is the CLI + HTTP gateway entrypoint for nftool: public-IP
// NAT and per-public-IP firewall policy on top of nftables. Every
// subcommand maps 1:1 to a Manager function and prints JSON to stdout, so
// it's directly usable for manual testing even with the HTTP layer
// running (checklist step 10).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"equnix.asia/nftool/internal/httpapi"
	"equnix.asia/nftool/internal/manager"
	"equnix.asia/nftool/internal/replication"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	mgr := manager.New()
	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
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
		err = cmdServe(mgr, args)
	case "-h", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		os.Exit(2)
	}

	if err != nil {
		printErr(err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `nftool - public-IP NAT & per-IP firewall gateway on nftables

Usage: nftool <command> [flags]

Commands:
  assign-host-block     --public-ip IP --local-ip IP
  assign-host-passthru  --public-ip IP --local-ip IP
  assign-port           --public-ip IP --public-port N --local-ip IP --local-port N --proto tcp|udp|icmp|any
  deassign               --id ID
  whitelist              --public-ip IP [--source-ip IP] [--port N] [--force]
  blacklist              --public-ip IP [--source-ip IP] [--port N] [--force]
  firewall-list          --public-ip IP
  assigned
  rate-limit             --public-ip IP --rate N --burst N
  logging                --public-ip IP --enabled true|false
  serve                  [--addr :8080] [--replicas host1,host2] [--mode eventual|strict] [--node-id name]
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

func cmdAssignHostBlock(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("assign-host-block", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	localIP := fs.String("local-ip", "", "local IP")
	fs.Parse(args)

	id, err := m.AssignHostBlock(*publicIP, *localIP)
	if err != nil {
		return err
	}
	printJSON(map[string]any{"id": id})
	return nil
}

func cmdAssignHostPassthru(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("assign-host-passthru", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	localIP := fs.String("local-ip", "", "local IP")
	fs.Parse(args)

	id, err := m.AssignHostPassthru(*publicIP, *localIP)
	if err != nil {
		return err
	}
	printJSON(map[string]any{"id": id})
	return nil
}

func cmdAssignPort(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("assign-port", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	publicPort := fs.Int("public-port", 0, "public port (0 for icmp/any)")
	localIP := fs.String("local-ip", "", "local IP")
	localPort := fs.Int("local-port", 0, "local port (0 for icmp/any)")
	proto := fs.String("proto", "tcp", "tcp|udp|icmp|any")
	fs.Parse(args)

	id, err := m.AssignPort(*publicIP, *publicPort, *localIP, *localPort, *proto)
	if err != nil {
		return err
	}
	printJSON(map[string]any{"id": id})
	return nil
}

func cmdDeassign(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("deassign", flag.ExitOnError)
	id := fs.Int("id", 0, "assignment ID")
	fs.Parse(args)

	cascaded, err := m.Deassign(int32(*id))
	if err != nil {
		return err
	}
	printJSON(map[string]any{"status": "ok", "cascaded": cascaded})
	return nil
}

func cmdWhitelist(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("whitelist", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	sourceIP := fs.String("source-ip", "", "source IP (empty = any)")
	port := fs.Int("port", 0, "port (0 = all ports)")
	force := fs.Bool("force", false, "override redundancy check")
	fs.Parse(args)

	id, err := m.Whitelist(*publicIP, *sourceIP, *port, *force)
	if err != nil {
		return err
	}
	printJSON(map[string]any{"id": id})
	return nil
}

func cmdBlacklist(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("blacklist", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	sourceIP := fs.String("source-ip", "", "source IP (empty = any)")
	port := fs.Int("port", 0, "port (0 = all ports)")
	force := fs.Bool("force", false, "override redundancy check")
	fs.Parse(args)

	id, err := m.Blacklist(*publicIP, *sourceIP, *port, *force)
	if err != nil {
		return err
	}
	printJSON(map[string]any{"id": id})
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
	fs.Parse(args)

	if err := m.SetRateLimit(*publicIP, *rate, *burst); err != nil {
		return err
	}
	printJSON(map[string]string{"status": "ok"})
	return nil
}

func cmdLogging(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("logging", flag.ExitOnError)
	publicIP := fs.String("public-ip", "", "public IP")
	enabled := fs.Bool("enabled", false, "enable/disable logging")
	fs.Parse(args)

	if err := m.EnableLogging(*publicIP, *enabled); err != nil {
		return err
	}
	printJSON(map[string]string{"status": "ok"})
	return nil
}

func cmdServe(m *manager.Manager, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", ":8080", "listen address")
	replicas := fs.String("replicas", "", "comma-separated replica base URLs")
	mode := fs.String("mode", "eventual", "replication mode: eventual|strict")
	nodeID := fs.String("node-id", "primary", "this node's identifier (X-Replicated-From)")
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

	srv := httpapi.New(m, repl)
	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	fmt.Fprintf(os.Stderr, "nftool HTTP API listening on %s (replication mode=%s, peers=%v)\n", *addr, *mode, peers)
	return httpSrv.ListenAndServe()
}
