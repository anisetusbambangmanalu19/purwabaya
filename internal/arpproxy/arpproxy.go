// Package arpproxy answers ARP requests on purwabaya's public-facing
// interface for whatever public IPs are currently managed (i.e. currently
// have at least one Assignment), on behalf of the upstream router — so a
// public IP purwabaya has been handed reaches this box at layer 2 without
// purwabaya ever aliasing it onto the interface (BR-08 still holds: the IP
// is never added as an interface address, only answered for over ARP).
//
// It never touches Manager/nftx's assign/deassign path directly. Like
// internal/counter, it polls nftx.LoadState on an interval and diffs the
// resulting public-IP set against what it's currently answering for — the
// same decoupled, poll-and-reconcile shape, so a crashed or restarted
// proxy self-heals from live kernel state instead of a call it might have
// missed.
package arpproxy

import (
	"context"
	"encoding/binary"
	"fmt"
	"log"
	"net"
	"os"
	"sync"
	"syscall"
	"time"

	"equnix.asia/purwabaya/internal/nftx"
)

// DefaultInterval is the default interval for resyncing the set of public
// IPs to answer ARP for against live nftables state.
const DefaultInterval = 30 * time.Second

const (
	etherTypeARP = 0x0806
	arpOpRequest = 1
	arpOpReply   = 2
	hwTypeEther  = 1
	protoTypeIP  = 0x0800
)

// Config holds the proxy configuration.
type Config struct {
	Iface    string        // interface to listen/reply on, e.g. "eth0"
	Interval time.Duration // resync interval against nftx.LoadState (default 30s)
}

// Proxy is the background ARP-reply daemon.
type Proxy struct {
	cfg    Config
	iface  *net.Interface
	logger *log.Logger

	fd int

	mu      sync.RWMutex
	targets map[string]bool // public IPs currently answered for

	wg      sync.WaitGroup
	cancel  context.CancelFunc
	running bool
	startMu sync.Mutex
}

// New resolves cfg.Iface and returns a Proxy ready to Start.
func New(cfg Config, logger *log.Logger) (*Proxy, error) {
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}
	iface, err := net.InterfaceByName(cfg.Iface)
	if err != nil {
		return nil, fmt.Errorf("arpproxy: interface %s: %w", cfg.Iface, err)
	}
	if len(iface.HardwareAddr) != 6 {
		return nil, fmt.Errorf("arpproxy: interface %s has no usable MAC address", cfg.Iface)
	}
	if logger == nil {
		logger = log.New(os.Stderr, "[arpproxy] ", log.LstdFlags)
	}
	return &Proxy{
		cfg:     cfg,
		iface:   iface,
		logger:  logger,
		targets: map[string]bool{},
	}, nil
}

// Start opens the raw ARP socket and begins the receive and resync loops.
// Requires CAP_NET_RAW (purwabaya already runs with CAP_NET_ADMIN for
// nftables; CAP_NET_RAW must be added separately for this feature).
func (p *Proxy) Start() error {
	p.startMu.Lock()
	defer p.startMu.Unlock()
	if p.running {
		return nil
	}

	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW, int(htons(syscall.ETH_P_ARP)))
	if err != nil {
		return fmt.Errorf("arpproxy: socket: %w", err)
	}
	// Recvfrom below blocks without this; a short timeout lets the receive
	// loop notice ctx.Done() promptly on Stop() instead of stalling until
	// the next ARP request arrives.
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Sec: 1}); err != nil {
		syscall.Close(fd)
		return fmt.Errorf("arpproxy: setsockopt SO_RCVTIMEO: %w", err)
	}
	sll := syscall.SockaddrLinklayer{
		Protocol: htons(syscall.ETH_P_ARP),
		Ifindex:  p.iface.Index,
	}
	if err := syscall.Bind(fd, &sll); err != nil {
		syscall.Close(fd)
		return fmt.Errorf("arpproxy: bind %s: %w", p.cfg.Iface, err)
	}

	p.fd = fd
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.running = true

	// Populate the target set before the receive loop starts answering,
	// rather than waiting out the first resync interval with nothing to
	// reply to.
	p.resync()

	p.wg.Add(2)
	go p.recvLoop(ctx)
	go p.syncLoop(ctx)

	p.logger.Printf("arp proxy started on %s (mac=%s, resync=%s)", p.cfg.Iface, p.iface.HardwareAddr, p.cfg.Interval)
	return nil
}

// Stop halts both loops, closes the socket, and waits for shutdown.
func (p *Proxy) Stop() {
	p.startMu.Lock()
	defer p.startMu.Unlock()
	if !p.running {
		return
	}
	p.cancel()
	p.wg.Wait()
	syscall.Close(p.fd)
	p.running = false
	p.logger.Printf("arp proxy stopped")
}

func (p *Proxy) syncLoop(ctx context.Context) {
	defer p.wg.Done()
	ticker := time.NewTicker(p.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.resync()
		}
	}
}

// resync reloads live nftables state and swaps the target-IP set to
// exactly the public IPs that currently have an Assignment.
func (p *Proxy) resync() {
	st, err := nftx.LoadState()
	if err != nil {
		p.logger.Printf("resync: load state: %v", err)
		return
	}
	next := make(map[string]bool, len(st.Assignments))
	for _, a := range st.Assignments {
		next[a.PublicIP] = true
	}

	p.mu.Lock()
	prev := p.targets
	p.targets = next
	p.mu.Unlock()

	for ip := range next {
		if !prev[ip] {
			p.logger.Printf("now answering ARP for %s", ip)
		}
	}
	for ip := range prev {
		if !next[ip] {
			p.logger.Printf("no longer answering ARP for %s", ip)
		}
	}
}

func (p *Proxy) isTarget(ip net.IP) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.targets[ip.String()]
}

func (p *Proxy) recvLoop(ctx context.Context) {
	defer p.wg.Done()
	buf := make([]byte, 1514)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		n, _, err := syscall.Recvfrom(p.fd, buf, 0)
		if err != nil {
			if err == syscall.EAGAIN || err == syscall.EWOULDBLOCK {
				continue
			}
			select {
			case <-ctx.Done():
				return
			default:
				p.logger.Printf("recvfrom: %v", err)
				continue
			}
		}
		p.handleFrame(buf[:n])
	}
}

func (p *Proxy) handleFrame(frame []byte) {
	if len(frame) < 14+28 {
		return
	}
	if binary.BigEndian.Uint16(frame[12:14]) != etherTypeARP {
		return
	}

	arp := frame[14:]
	if binary.BigEndian.Uint16(arp[6:8]) != arpOpRequest {
		return
	}

	sha := net.HardwareAddr(arp[8:14])
	spa := net.IP(arp[14:18])
	tpa := net.IP(arp[24:28])

	if !p.isTarget(tpa) {
		return
	}

	p.logger.Printf("ARP request for %s from %s (%s), replying with %s", tpa, spa, sha, p.iface.HardwareAddr)
	if err := p.sendReply(sha, spa, tpa); err != nil {
		p.logger.Printf("send reply for %s: %v", tpa, err)
	}
}

func (p *Proxy) sendReply(dstMAC net.HardwareAddr, dstIP, myIP net.IP) error {
	arpPayload := make([]byte, 28)
	binary.BigEndian.PutUint16(arpPayload[0:2], hwTypeEther)
	binary.BigEndian.PutUint16(arpPayload[2:4], protoTypeIP)
	arpPayload[4] = 6
	arpPayload[5] = 4
	binary.BigEndian.PutUint16(arpPayload[6:8], arpOpReply)
	copy(arpPayload[8:14], p.iface.HardwareAddr)
	copy(arpPayload[14:18], myIP.To4())
	copy(arpPayload[18:24], dstMAC)
	copy(arpPayload[24:28], dstIP.To4())

	frame := make([]byte, 14+len(arpPayload))
	copy(frame[0:6], dstMAC)
	copy(frame[6:12], p.iface.HardwareAddr)
	binary.BigEndian.PutUint16(frame[12:14], etherTypeARP)
	copy(frame[14:], arpPayload)

	sll := syscall.SockaddrLinklayer{
		Ifindex: p.iface.Index,
		Halen:   6,
	}
	copy(sll.Addr[:6], dstMAC)

	return syscall.Sendto(p.fd, frame, 0, &sll)
}

func htons(i uint16) uint16 {
	return (i<<8)&0xff00 | i>>8
}
