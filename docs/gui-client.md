# cmd/purwabaya-gui/internal/client

```text
package client // import "equnix.asia/purwabaya/cmd/purwabaya-gui/internal/client"

Package client is a thin HTTP client over purwabaya's JSON API (openapi.yaml),
used by the Fyne GUI in cmd/purwabaya-gui. One method per endpoint the
GUI drives (assignment/ACL management); billing, replication, and sync
are intentionally not covered here — those are Caraka Cloud's job, not an
interactive operator GUI's.

TYPES

type ACLEntry struct {
	ID          int32  `json:"id"`
	PublicIP    string `json:"public_ip"`
	SourceIP    string `json:"source_ip"`
	Port        int    `json:"port"`
	Action      string `json:"action"`
	AutoCreated bool   `json:"auto_created"`
	CreatedAt   string `json:"created_at"`
}
    ACLEntry is one row of GET /firewall.

type APIError struct {
	StatusCode int
	Message    string `json:"error"`
	Code       string `json:"code"`
}
    APIError is the {error, code} body purwabaya's HTTP API returns on any
    non-2xx response (see openapi.yaml's Error schema).

func (e *APIError) Error() string

type AssignedIPSummary struct {
	PublicIP    string       `json:"public_ip"`
	Mode        string       `json:"mode"`
	Assignments []Assignment `json:"assignments"`
	Settings    IPSettings   `json:"settings"`
}
    AssignedIPSummary is one row of GET /assigned.

type Assignment struct {
	ID         int32  `json:"id"`
	Type       string `json:"type"`
	PublicIP   string `json:"public_ip"`
	PublicPort int    `json:"public_port"`
	LocalIP    string `json:"local_ip"`
	LocalPort  int    `json:"local_port"`
	Proto      string `json:"proto"`
	UserID     int32  `json:"user_id"`
	CreatedAt  string `json:"created_at"`
}
    Assignment is one entry in AssignedIPSummary.Assignments.

type Client struct {
	BaseURL       string // e.g. http://127.0.0.1:8080/api/v1, no trailing slash
	SessionHeader string // value sent as X-Session-Id; empty before a session exists
	HTTP          *http.Client
}
    Client talks to one purwabaya server. Not safe for concurrent mutation
    of BaseURL/SessionHeader while requests are in flight — the GUI only ever
    changes them from the Connection tab while idle.

func New(baseURL string) *Client
    New returns a Client with a sane request timeout. baseURL should not have a
    trailing slash.

func (c *Client) AssignHostBlock(publicIP, localIP string, userID int32, dryRun bool) (SequenceResponse, error)
    AssignHostBlock: POST /assign/host-block.

func (c *Client) AssignHostPassthru(publicIP, localIP string, userID int32, dryRun bool) (SequenceResponse, error)
    AssignHostPassthru: POST /assign/host-passthru.

func (c *Client) AssignPort(publicIP string, publicPort int, localIP string, localPort int, proto string, userID int32, dryRun bool) (SequenceResponse, error)
    AssignPort: POST /assign/port. For proto icmp/any, publicPort/localPort must
    be 0 (enforced by the caller — see internal/ui/assign.go).

func (c *Client) Blacklist(publicIP, sourceIP string, port int, dryRun, force bool) (IDResponse, error)
    Blacklist: POST /firewall/blacklist.

func (c *Client) Deassign(sequence int64, dryRun bool) (DeassignResponse, error)
    Deassign: POST /deassign.

func (c *Client) ListAssigned() ([]AssignedIPSummary, error)
    ListAssigned: GET /assigned.

func (c *Client) ListFirewall(publicIP string) ([]ACLEntry, error)
    ListFirewall: GET /firewall?public_ip=.

func (c *Client) NewSessionDisabled() (sessionID string, err error)
    NewSessionDisabled hits POST /session with no body, for a server running
    with $PURWABAYA_SESSION_AUTH off — returns the opaque convenience session id
    to use as X-Session-Id verbatim.

func (c *Client) NewSessionEncrypted(encryptedSessionB64 string) (nodeID int32, err error)
    NewSessionEncrypted POSTs an already-RSA-OAEP-encrypted, base64-encoded
    session payload (see internal/session.EncryptSessionPayload) for a server
    running with session auth enabled. Returns node_id echoed back by the
    server; the caller must reuse encryptedSessionB64 itself (not the plaintext
    id) as X-Session-Id on every later request — see internal/sessionauth's doc
    comment.

func (c *Client) SetLogging(publicIP string, enabled, dryRun bool) (StatusResponse, error)
    SetLogging: POST /logging.

func (c *Client) SetRateLimit(publicIP string, rate, burst int, dryRun bool) (StatusResponse, error)
    SetRateLimit: POST /rate-limit.

func (c *Client) Whitelist(publicIP, sourceIP string, port int, dryRun, force bool) (IDResponse, error)
    Whitelist: POST /firewall/whitelist.

type DeassignResponse struct {
	Status     string `json:"status"`
	Cascaded   bool   `json:"cascaded"`
	DryRun     bool   `json:"dry_run"`
	DryRunPath string `json:"dry_run_path"`
}
    DeassignResponse is returned by POST /deassign.

type IDResponse struct {
	ID         int32  `json:"id"`
	DryRun     bool   `json:"dry_run"`
	DryRunPath string `json:"dry_run_path"`
}
    IDResponse is returned by the whitelist/blacklist endpoints.

type IPSettings struct {
	PublicIP     string `json:"public_ip"`
	RateLimitPPS int    `json:"rate_limit_pps"`
	RateBurst    int    `json:"rate_burst"`
	LoggingOn    bool   `json:"logging_on"`
}
    IPSettings is the rate-limit/logging settings block of AssignedIPSummary.

type SequenceResponse struct {
	Sequence   int64  `json:"sequence"`
	DryRun     bool   `json:"dry_run"`
	DryRunPath string `json:"dry_run_path"`
}
    SequenceResponse is returned by all three assign endpoints.

type StatusResponse struct {
	Status     string `json:"status"`
	DryRun     bool   `json:"dry_run"`
	DryRunPath string `json:"dry_run_path"`
}
    StatusResponse is returned by /rate-limit and /logging.

```
