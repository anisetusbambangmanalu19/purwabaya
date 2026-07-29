# equnix.asia/purwabaya/internal/model

```text
package model // import "equnix.asia/purwabaya/internal/model"

Package model holds the data types persisted by purwabaya: NAT assignments,
firewall ACL entries, and per-public-IP settings.

TYPES

type ACLAction string

const (
	ACLWhitelist ACLAction = "whitelist"
	ACLBlacklist ACLAction = "blacklist"
)
type ACLEntry struct {
	ID          int32     `json:"id"`
	PublicIP    string    `json:"public_ip"`
	SourceIP    string    `json:"source_ip,omitempty"` // "" = any source
	Port        int       `json:"port,omitempty"`      // 0 = all ports
	Action      ACLAction `json:"action"`
	AutoCreated bool      `json:"auto_created"`
	CreatedAt   time.Time `json:"created_at"`
}
    ACLEntry is one firewall exception (whitelist or blacklist) for a public IP.

type AssignedIPSummary struct {
	PublicIP    string         `json:"public_ip"`
	Mode        AssignmentType `json:"mode"`
	Assignments []Assignment   `json:"assignments"`
	Settings    IPSettings     `json:"settings"`
}
    AssignedIPSummary is a read-model view of everything purwabaya knows about
    one managed public IP: which assignment(s) define it, and its settings.

type Assignment struct {
	ID         int32          `json:"id"`
	Type       AssignmentType `json:"type"`
	PublicIP   string         `json:"public_ip"`
	PublicPort int            `json:"public_port,omitempty"`
	LocalIP    string         `json:"local_ip"`
	LocalPort  int            `json:"local_port,omitempty"`
	Proto      string         `json:"proto,omitempty"` // tcp/udp/icmp/any, TypePort only
	UserID     int32          `json:"user_id,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
}
    Assignment is one NAT mapping: a host-level (all ports) or a single
    public_ip:public_port -> local_ip:local_port mapping.

type AssignmentType string

const (
	TypeHostBlock    AssignmentType = "host_block"
	TypeHostPassthru AssignmentType = "host_passthru"
	TypePort         AssignmentType = "port"
)
type IPSettings struct {
	PublicIP     string `json:"public_ip"`
	RateLimitPPS int    `json:"rate_limit_pps,omitempty"`
	RateBurst    int    `json:"rate_burst,omitempty"`
	LoggingOn    bool   `json:"logging_on"`
}
    IPSettings is the rate-limit and logging configuration for one public IP.

```
