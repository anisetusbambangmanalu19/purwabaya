# equnix.asia/purwabaya/internal/ipalias

```text
package ipalias // import "equnix.asia/purwabaya/internal/ipalias"

Package ipalias shells out to the `ip`(8) binary (iproute2) to attach or remove
a public IP as a /32 alias on a local interface, and to detect which interface
the host would use to reach the public internet. This is the same "never link
netlink directly, always shell out to a CLI tool" approach internal/nftx takes
with `nft` — nftx remains the only package that talks to `nft`, this package is
`ip`'s equivalent.

CONSTANTS

const DefaultProbeIP = "1.1.1.1"
    DefaultProbeIP is a fixed, globally-routable address used only to ask the
    kernel's routing table which interface/route it would pick — no packet is
    actually sent to it (see DetectWANIface).


FUNCTIONS

func AddAlias(iface, ip string) error
    AddAlias runs `ip addr add <ip>/32 dev <iface>`. If ip is already configured
    on iface (RTNETLINK "File exists" — e.g. a prior purwabaya run already added
    it, or an operator did), that's treated as success rather than an error,
    mirroring nftx.Bootstrap's create-if-absent idempotency: assigning the same
    public IP twice must never fail here.

func DelAlias(iface, ip string) error
    DelAlias runs `ip addr del <ip>/32 dev <iface>`. If ip is already absent
    from iface (RTNETLINK "Cannot assign requested address"), that's treated
    as success rather than an error, mirroring nftx.DeleteTables' best-effort
    teardown tolerance.

func DetectWANIface(probe string) (iface string, err error)
    DetectWANIface asks the kernel which interface it would use to reach probe,
    via `ip route get <probe>` — a pure routing-table lookup, no packet is sent.
    Used to resolve --wan-iface=auto into a device name without the operator
    having to already know it.

```
