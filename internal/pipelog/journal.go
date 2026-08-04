package pipelog

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"log"
	"net"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	srcRe = regexp.MustCompile(`SRC=(\S+)`)
	dstRe = regexp.MustCompile(`DST=(\S+)`)
	sptRe = regexp.MustCompile(`SPT=(\S+)`)
	dptRe = regexp.MustCompile(`DPT=(\S+)`)
)

// StartJournalTail runs `journalctl -kf -o cat` as a subprocess and feeds
// every PWSYN/PWFIN line the kernel logs (see internal/nftx's
// synLogRuleText/finLogRuleText) into tracker and txLog: a PWSYN line
// opens a pipe (Tracker.Open), a PWFIN line closes it (Tracker.Close) and,
// if it matched an open pipe, appends the resulting Transaction. The nft
// log line already carries the standard netfilter SRC=/DST=/SPT=/DPT=
// fields regardless of the "-o cat" journalctl formatting, since that
// flag only strips journald's own metadata, not the kernel message text.
//
// The returned stop func kills the subprocess and waits for the scanning
// goroutine to exit before returning, so callers can rely on no more
// Tracker/TransactionLog activity happening once it returns.
func StartJournalTail(tracker *Tracker, txLog *TransactionLog) (stop func(), err error) {
	cmd := exec.Command("journalctl", "-kf", "-o", "cat")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("pipelog: journalctl stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		stdout.Close() // Start failed, so Wait will never run to close this for us
		return nil, fmt.Errorf("pipelog: start journalctl: %w", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.Contains(line, "PWSYN: "):
				handleSyn(tracker, line)
			case strings.Contains(line, "PWFIN: "):
				handleFin(tracker, txLog, line)
			}
		}
	}()

	return func() {
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
		<-done
		cmd.Wait()
	}, nil
}

func handleSyn(tracker *Tracker, line string) {
	ipSender, publicIP, srcPort, dstPort, ok := parseTuple(line)
	if !ok {
		return
	}
	tracker.Open(ipSender, publicIP, srcPort, dstPort, time.Now())
}

func handleFin(tracker *Tracker, txLog *TransactionLog, line string) {
	ipSender, publicIP, srcPort, dstPort, ok := parseTuple(line)
	if !ok {
		return
	}
	tx, ok := tracker.Close(ipSender, publicIP, srcPort, dstPort, time.Now())
	if !ok {
		// FIN for a pipe purwabaya never saw the SYN for (e.g. pipelog
		// started after the connection did) — nothing to append.
		return
	}
	if err := txLog.Append(tx); err != nil {
		log.Printf("pipelog: append transaction: %v", err)
	}
}

// parseTuple extracts the 4-tuple a PWSYN/PWFIN log line carries via the
// kernel's standard netfilter log fields, packing both IPs the same way
// billing.EgressRecord.IPSender is packed elsewhere.
func parseTuple(line string) (ipSender, publicIP uint32, srcPort, dstPort uint16, ok bool) {
	src := matchOne(srcRe, line)
	dst := matchOne(dstRe, line)
	spt := matchOne(sptRe, line)
	dpt := matchOne(dptRe, line)
	if src == "" || dst == "" || spt == "" || dpt == "" {
		return 0, 0, 0, 0, false
	}
	ipSender = packIP(src)
	publicIP = packIP(dst)
	sp, err1 := strconv.Atoi(spt)
	dp, err2 := strconv.Atoi(dpt)
	if ipSender == 0 || publicIP == 0 || err1 != nil || err2 != nil {
		return 0, 0, 0, 0, false
	}
	return ipSender, publicIP, uint16(sp), uint16(dp), true
}

func matchOne(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return m[1]
}

// packIP packs an IPv4 dotted-quad string into a uint32, matching
// billing/collector.go's ipToUint32. Returns 0 for anything that isn't a
// valid IPv4 address.
func packIP(ip string) uint32 {
	v4 := net.ParseIP(ip).To4()
	if v4 == nil {
		return 0
	}
	return binary.BigEndian.Uint32(v4)
}
