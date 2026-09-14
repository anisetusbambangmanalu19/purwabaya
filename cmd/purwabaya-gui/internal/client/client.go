// Package client is a thin HTTP client over purwabaya's JSON API
// (openapi.yaml), used by the Fyne GUI in cmd/purwabaya-gui. One method
// per endpoint the GUI drives (assignment/ACL management); billing,
// replication, and sync are intentionally not covered here — those are
// Caraka Cloud's job, not an interactive operator GUI's.
package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Client talks to one purwabaya server. Not safe for concurrent
// mutation of BaseURL/SessionHeader while requests are in flight — the
// GUI only ever changes them from the Connection tab while idle.
type Client struct {
	BaseURL       string // e.g. http://127.0.0.1:8080/api/v1, no trailing slash
	SessionHeader string // value sent as X-Session-Id; empty before a session exists
	HTTP          *http.Client
}

// New returns a Client with a sane request timeout. baseURL should not
// have a trailing slash.
func New(baseURL string) *Client {
	return &Client{
		BaseURL: baseURL,
		HTTP:    &http.Client{Timeout: 15 * time.Second},
	}
}

// do sends method+path with body JSON-encoded (nil for none), decodes a
// non-2xx response into APIError, and JSON-decodes a 2xx response body
// into out (nil to discard it).
func (c *Client) do(method, path string, body, out any) error {
	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		reqBody = bytes.NewReader(b)
	}

	req, err := http.NewRequest(method, c.BaseURL+path, reqBody)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.SessionHeader != "" {
		req.Header.Set("X-Session-Id", c.SessionHeader)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s %s: read response: %w", method, path, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := &APIError{StatusCode: resp.StatusCode}
		if len(respBody) > 0 {
			_ = json.Unmarshal(respBody, apiErr)
		}
		if apiErr.Message == "" {
			apiErr.Message = string(respBody)
		}
		return apiErr
	}

	if out != nil && len(respBody) > 0 {
		if err := json.Unmarshal(respBody, out); err != nil {
			return fmt.Errorf("%s %s: decode response: %w", method, path, err)
		}
	}
	return nil
}

// --- Session (POST /session) ---

// NewSessionDisabled hits POST /session with no body, for a server
// running with $PURWABAYA_SESSION_AUTH off — returns the opaque
// convenience session id to use as X-Session-Id verbatim.
func (c *Client) NewSessionDisabled() (sessionID string, err error) {
	var resp struct {
		SessionID string `json:"session_id"`
	}
	if err := c.do(http.MethodPost, "/session", nil, &resp); err != nil {
		return "", err
	}
	return resp.SessionID, nil
}

// NewSessionEncrypted POSTs an already-RSA-OAEP-encrypted, base64-encoded
// session payload (see internal/session.EncryptSessionPayload) for a
// server running with session auth enabled. Returns node_id echoed back
// by the server; the caller must reuse encryptedSessionB64 itself (not
// the plaintext id) as X-Session-Id on every later request — see
// internal/sessionauth's doc comment.
func (c *Client) NewSessionEncrypted(encryptedSessionB64 string) (nodeID int32, err error) {
	req := struct {
		EncryptedSession string `json:"encrypted_session"`
	}{EncryptedSession: encryptedSessionB64}
	var resp struct {
		NodeID int32 `json:"node_id"`
	}
	if err := c.do(http.MethodPost, "/session", req, &resp); err != nil {
		return 0, err
	}
	return resp.NodeID, nil
}

// --- Assignment ---

// SequenceResponse is returned by all three assign endpoints.
type SequenceResponse struct {
	Sequence   int64  `json:"sequence"`
	DryRun     bool   `json:"dry_run"`
	DryRunPath string `json:"dry_run_path"`
}

type assignHostRequest struct {
	PublicIP string `json:"public_ip"`
	LocalIP  string `json:"local_ip"`
	UserID   int32  `json:"user_id,omitempty"`
	DryRun   bool   `json:"dry_run,omitempty"`
}

// AssignHostBlock: POST /assign/host-block.
func (c *Client) AssignHostBlock(publicIP, localIP string, userID int32, dryRun bool) (SequenceResponse, error) {
	var out SequenceResponse
	err := c.do(http.MethodPost, "/assign/host-block", assignHostRequest{publicIP, localIP, userID, dryRun}, &out)
	return out, err
}

// AssignHostPassthru: POST /assign/host-passthru.
func (c *Client) AssignHostPassthru(publicIP, localIP string, userID int32, dryRun bool) (SequenceResponse, error) {
	var out SequenceResponse
	err := c.do(http.MethodPost, "/assign/host-passthru", assignHostRequest{publicIP, localIP, userID, dryRun}, &out)
	return out, err
}

type assignPortRequest struct {
	PublicIP   string `json:"public_ip"`
	PublicPort int    `json:"public_port"`
	LocalIP    string `json:"local_ip"`
	LocalPort  int    `json:"local_port"`
	Proto      string `json:"proto"`
	UserID     int32  `json:"user_id,omitempty"`
	DryRun     bool   `json:"dry_run,omitempty"`
}

// AssignPort: POST /assign/port. For proto icmp/any, publicPort/localPort
// must be 0 (enforced by the caller — see internal/ui/assign.go).
func (c *Client) AssignPort(publicIP string, publicPort int, localIP string, localPort int, proto string, userID int32, dryRun bool) (SequenceResponse, error) {
	var out SequenceResponse
	err := c.do(http.MethodPost, "/assign/port", assignPortRequest{publicIP, publicPort, localIP, localPort, proto, userID, dryRun}, &out)
	return out, err
}

// DeassignResponse is returned by POST /deassign.
type DeassignResponse struct {
	Status     string `json:"status"`
	Cascaded   bool   `json:"cascaded"`
	DryRun     bool   `json:"dry_run"`
	DryRunPath string `json:"dry_run_path"`
}

// Deassign: POST /deassign.
func (c *Client) Deassign(sequence int64, dryRun bool) (DeassignResponse, error) {
	req := struct {
		Sequence int64 `json:"sequence"`
		DryRun   bool  `json:"dry_run,omitempty"`
	}{sequence, dryRun}
	var out DeassignResponse
	err := c.do(http.MethodPost, "/deassign", req, &out)
	return out, err
}

// --- Firewall (ACL) ---

// IDResponse is returned by the whitelist/blacklist endpoints.
type IDResponse struct {
	ID         int32  `json:"id"`
	DryRun     bool   `json:"dry_run"`
	DryRunPath string `json:"dry_run_path"`
}

type aclRequest struct {
	PublicIP string `json:"public_ip"`
	SourceIP string `json:"source_ip,omitempty"`
	Port     int    `json:"port,omitempty"`
	DryRun   bool   `json:"dry_run,omitempty"`
	Force    bool   `json:"force,omitempty"`
}

// Whitelist: POST /firewall/whitelist.
func (c *Client) Whitelist(publicIP, sourceIP string, port int, dryRun, force bool) (IDResponse, error) {
	var out IDResponse
	err := c.do(http.MethodPost, "/firewall/whitelist", aclRequest{publicIP, sourceIP, port, dryRun, force}, &out)
	return out, err
}

// Blacklist: POST /firewall/blacklist.
func (c *Client) Blacklist(publicIP, sourceIP string, port int, dryRun, force bool) (IDResponse, error) {
	var out IDResponse
	err := c.do(http.MethodPost, "/firewall/blacklist", aclRequest{publicIP, sourceIP, port, dryRun, force}, &out)
	return out, err
}

// ACLEntry is one row of GET /firewall.
type ACLEntry struct {
	ID          int32  `json:"id"`
	PublicIP    string `json:"public_ip"`
	SourceIP    string `json:"source_ip"`
	Port        int    `json:"port"`
	Action      string `json:"action"`
	AutoCreated bool   `json:"auto_created"`
	CreatedAt   string `json:"created_at"`
}

// ListFirewall: GET /firewall?public_ip=.
func (c *Client) ListFirewall(publicIP string) ([]ACLEntry, error) {
	var out []ACLEntry
	q := url.Values{"public_ip": {publicIP}}
	err := c.do(http.MethodGet, "/firewall?"+q.Encode(), nil, &out)
	return out, err
}

// --- Assigned IPs ---

// Assignment is one entry in AssignedIPSummary.Assignments.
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

// IPSettings is the rate-limit/logging settings block of AssignedIPSummary.
type IPSettings struct {
	PublicIP     string `json:"public_ip"`
	RateLimitPPS int    `json:"rate_limit_pps"`
	RateBurst    int    `json:"rate_burst"`
	LoggingOn    bool   `json:"logging_on"`
}

// AssignedIPSummary is one row of GET /assigned.
type AssignedIPSummary struct {
	PublicIP    string       `json:"public_ip"`
	Mode        string       `json:"mode"`
	Assignments []Assignment `json:"assignments"`
	Settings    IPSettings   `json:"settings"`
}

// ListAssigned: GET /assigned.
func (c *Client) ListAssigned() ([]AssignedIPSummary, error) {
	var out []AssignedIPSummary
	err := c.do(http.MethodGet, "/assigned", nil, &out)
	return out, err
}

// --- Rate limit & logging ---

// StatusResponse is returned by /rate-limit and /logging.
type StatusResponse struct {
	Status     string `json:"status"`
	DryRun     bool   `json:"dry_run"`
	DryRunPath string `json:"dry_run_path"`
}

// SetRateLimit: POST /rate-limit.
func (c *Client) SetRateLimit(publicIP string, rate, burst int, dryRun bool) (StatusResponse, error) {
	req := struct {
		PublicIP string `json:"public_ip"`
		Rate     int    `json:"rate"`
		Burst    int    `json:"burst"`
		DryRun   bool   `json:"dry_run,omitempty"`
	}{publicIP, rate, burst, dryRun}
	var out StatusResponse
	err := c.do(http.MethodPost, "/rate-limit", req, &out)
	return out, err
}

// SetLogging: POST /logging.
func (c *Client) SetLogging(publicIP string, enabled, dryRun bool) (StatusResponse, error) {
	req := struct {
		PublicIP string `json:"public_ip"`
		Enabled  bool   `json:"enabled"`
		DryRun   bool   `json:"dry_run,omitempty"`
	}{publicIP, enabled, dryRun}
	var out StatusResponse
	err := c.do(http.MethodPost, "/logging", req, &out)
	return out, err
}
