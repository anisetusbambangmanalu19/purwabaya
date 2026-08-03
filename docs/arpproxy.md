# equnix.asia/purwabaya/internal/arpproxy

```text
package arpproxy // import "equnix.asia/purwabaya/internal/arpproxy"

Package arpproxy answers ARP requests on purwabaya's public-facing interface
for whatever public IPs are currently managed (i.e. currently have at least one
Assignment), on behalf of the upstream router — so a public IP purwabaya has
been handed reaches this box at layer 2 without purwabaya ever aliasing it onto
the interface (BR-08 still holds: the IP is never added as an interface address,
only answered for over ARP).

It never touches Manager/nftx's assign/deassign path directly. Like
internal/counter, it polls nftx.LoadState on an interval and diffs the resulting
public-IP set against what it's currently answering for — the same decoupled,
poll-and-reconcile shape, so a crashed or restarted proxy self-heals from live
kernel state instead of a call it might have missed.

CONSTANTS

const DefaultInterval = 30 * time.Second
    DefaultInterval is the default interval for resyncing the set of public IPs
    to answer ARP for against live nftables state.


TYPES

type Config struct {
	Iface    string        // interface to listen/reply on, e.g. "eth0"
	Interval time.Duration // resync interval against nftx.LoadState (default 30s)
}
    Config holds the proxy configuration.

type Proxy struct {
	// Has unexported fields.
}
    Proxy is the background ARP-reply daemon.

func New(cfg Config, logger *log.Logger) (*Proxy, error)
    New resolves cfg.Iface and returns a Proxy ready to Start.

func (p *Proxy) Start() error
    Start opens the raw ARP socket and begins the receive and resync loops.
    Requires CAP_NET_RAW (purwabaya already runs with CAP_NET_ADMIN for
    nftables; CAP_NET_RAW must be added separately for this feature).

func (p *Proxy) Stop()
    Stop halts both loops, closes the socket, and waits for shutdown.

```
