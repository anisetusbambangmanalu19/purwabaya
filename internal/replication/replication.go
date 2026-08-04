// Package replication forwards every mutating purwabaya API call to
// configured "mainwall" peer node(s), so both stay in sync (brief §10).
// The HTTP layer decides *what* to forward (method/path/body/session);
// this package only decides *how*: synchronously (strict) or
// fire-and-forget with bounded retry (eventual, the recommended default).
package replication

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const replicatedFromHeader = "X-Replicated-From"
const sessionHeader = "X-Session-Id"
const assignedIDHeader = "X-Assigned-Id"

// Operation is one mutating call to replay on a peer, verbatim.
type Operation struct {
	Method    string `json:"method"`
	Path      string `json:"path"`
	Body      []byte `json:"body"`
	SessionID string `json:"session_id"`
	// AssignedID is set for create operations (assign/whitelist/blacklist):
	// the ID the primary already generated, sent as a header rather than a
	// body field so the public request schema never has to mention "id" —
	// callers never supply one, purwabaya always generates it (FR-20 only
	// needs the replica to apply the *same* ID, which is an internal
	// primary<->replica concern, not a caller-facing one).
	AssignedID int32 `json:"assigned_id,omitempty"`
}

type PendingEntry struct {
	Peer      string    `json:"peer"`
	Op        Operation `json:"op"`
	Attempts  int       `json:"attempts"`
	LastError string    `json:"last_error,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Replicator forwards an Operation to every configured peer. Push never
// blocks the caller in eventual mode; it returns an error in strict mode
// if any peer failed, which the HTTP layer maps to 502.
type Replicator interface {
	Push(op Operation) error
	ListPending() []PendingEntry
	Resync(peer string) error
	SendOnce(peer string, op Operation) (statusCode int, err error)
}

type Mode string

const (
	ModeEventual Mode = "eventual"
	ModeStrict   Mode = "strict"
)

type Config struct {
	Peers      []string
	Mode       Mode
	NodeID     string // sent as X-Replicated-From, so the peer won't re-forward
	MaxRetries int
	HTTPClient *http.Client
}

func New(cfg Config) Replicator {
	if cfg.MaxRetries <= 0 {
		cfg.MaxRetries = 3
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	}
	if cfg.Mode == "" {
		cfg.Mode = ModeEventual
	}
	return &replicator{cfg: cfg}
}

type replicator struct {
	cfg     Config
	mu      sync.Mutex
	pending []PendingEntry
}

func (r *replicator) Push(op Operation) error {
	if len(r.cfg.Peers) == 0 {
		return nil
	}
	if r.cfg.Mode == ModeStrict {
		var firstErr error
		for _, peer := range r.cfg.Peers {
			if err := r.send(peer, op); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		return firstErr
	}

	// Eventual: reply to the caller immediately, retry in the background.
	for _, peer := range r.cfg.Peers {
		go r.pushEventual(peer, op)
	}
	return nil
}

func (r *replicator) pushEventual(peer string, op Operation) {
	var lastErr error
	for attempt := 1; attempt <= r.cfg.MaxRetries; attempt++ {
		if err := r.send(peer, op); err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt) * 200 * time.Millisecond)
			continue
		}
		return
	}
	r.mu.Lock()
	r.pending = append(r.pending, PendingEntry{
		Peer:      peer,
		Op:        op,
		Attempts:  r.cfg.MaxRetries,
		LastError: lastErr.Error(),
		CreatedAt: time.Now(),
	})
	r.mu.Unlock()
}

func (r *replicator) send(peer string, op Operation) error {
	ctx, cancel := context.WithTimeout(context.Background(), r.cfg.HTTPClient.Timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, op.Method, peer+op.Path, bytes.NewReader(op.Body))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(sessionHeader, op.SessionID)
	req.Header.Set(replicatedFromHeader, r.cfg.NodeID)
	if op.AssignedID != 0 {
		req.Header.Set(assignedIDHeader, strconv.Itoa(int(op.AssignedID)))
	}

	resp, err := r.cfg.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", op.Method, peer+op.Path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%s %s: status %d: %s", op.Method, peer+op.Path, resp.StatusCode, string(body))
	}
	return nil
}

// SendOnce performs one synchronous, one-shot send of op to peer and
// returns the peer's HTTP status code (0 if the request itself couldn't
// be built/sent, in which case err is set). Unlike Push, a non-2xx
// response is not retried and never becomes a PendingEntry — this is for
// callers that expect a particular non-2xx status as a routine, non-error
// outcome (bootstrap replay treats 409 as "already caught up") and would
// otherwise waste Push's retries on a status that will never change.
func (r *replicator) SendOnce(peer string, op Operation) (statusCode int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), r.cfg.HTTPClient.Timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, op.Method, peer+op.Path, bytes.NewReader(op.Body))
	if err != nil {
		return 0, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(sessionHeader, op.SessionID)
	req.Header.Set(replicatedFromHeader, r.cfg.NodeID)
	if op.AssignedID != 0 {
		req.Header.Set(assignedIDHeader, strconv.Itoa(int(op.AssignedID)))
	}

	resp, err := r.cfg.HTTPClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%s %s: %w", op.Method, peer+op.Path, err)
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

func (r *replicator) ListPending() []PendingEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]PendingEntry, len(r.pending))
	copy(out, r.pending)
	return out
}

// Resync re-pushes every currently pending operation to the given peer.
// It is a recovery aid for "the replica was down, now it's back" — it
// does not perform a full state diff/reconciliation, since that would
// require idempotent upsert semantics the replica API doesn't expose in
// v1 (assign/whitelist/etc. reject re-creating something that already
// exists). Operators recovering a replica from a longer outage should
// tear down and re-run the smoke/bootstrap flow instead.
func (r *replicator) Resync(peer string) error {
	r.mu.Lock()
	toRetry := make([]PendingEntry, 0, len(r.pending))
	remaining := r.pending[:0]
	for _, p := range r.pending {
		if p.Peer == peer {
			toRetry = append(toRetry, p)
		} else {
			remaining = append(remaining, p)
		}
	}
	r.pending = remaining
	r.mu.Unlock()

	var firstErr error
	for _, p := range toRetry {
		if err := r.send(peer, p.Op); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			r.mu.Lock()
			p.Attempts++
			p.LastError = err.Error()
			r.pending = append(r.pending, p)
			r.mu.Unlock()
		}
	}
	return firstErr
}

// IsReplicated reports whether an incoming request already went through a
// replication forward (FR-21: a replica must not re-forward it again).
func IsReplicated(h http.Header) bool {
	return h.Get(replicatedFromHeader) != ""
}

// AssignedIDFromHeader extracts the primary-generated ID from a replicated
// create request, if present (0, false otherwise). Only meaningful when
// IsReplicated(h) is true — a normal caller never sets this header.
func AssignedIDFromHeader(h http.Header) (int32, bool) {
	v := h.Get(assignedIDHeader)
	if v == "" {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, false
	}
	return int32(n), true
}

const SessionHeader = sessionHeader
