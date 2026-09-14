package billing

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"time"
)

// DefaultPushTCPAddr is Caraka Cloud's dev raw TCP ingest listener.
// Override with --checkpoint-tcp-addr for other environments; empty
// disables this path entirely.
const DefaultPushTCPAddr = "dev.caraka.cloud:9280"

// PushConn is a persistent TCP connection to Caraka Cloud's checkpoint
// ingest listener, reused across checkpoint ticks instead of dialing a
// fresh connection every push — Push lazily dials on first use (or after
// a previous failure closed the connection) and keeps it open across
// calls. Not safe for concurrent use — same single-caller assumption as
// CheckpointLog (the checkpoint ticker loop, or one HTTP request at a
// time via the on-demand /billing/checkpoint endpoint).
type PushConn struct {
	addr   string
	nodeID int32
	conn   net.Conn
	r      *bufio.Reader
}

// NewPushConn returns a PushConn targeting addr. No connection is opened
// yet — that happens lazily on the first Push call. nodeID is sent once,
// as a raw 4-byte big-endian handshake, right after each fresh dial — see
// Push's doc comment.
func NewPushConn(addr string, nodeID int32) *PushConn {
	return &PushConn{addr: addr, nodeID: nodeID}
}

// Push writes payload — the checkpoint log's own raw bytes, see
// CheckpointLog.ReadBytes — over p's persistent TCP connection as-is, no
// extra wrapping/encryption/JSON/other transform added on top. Billing
// checkpoint pushes are plain, unencrypted raw gob bytes; an encryption
// scheme was tried here and deliberately removed — don't reintroduce one
// without being asked.
//
// If no connection is currently open (first call, or the previous call
// left one broken), Push dials a fresh one and immediately writes
// p.nodeID as a raw 4-byte big-endian handshake, once — Caraka Cloud's
// listener reads this once per connection, before any framed entries, to
// know which node the rest of the connection's pushes belong to. It is
// not repeated on later Push calls that reuse the same connection.
//
// payload is not itself a bare gob stream, though: it's already framed
// at the CheckpointLog level as one or more repetitions of [4-byte
// big-endian length][that many bytes of one self-contained gob-encoded
// CheckpointEntry] — see CheckpointLog's doc comment for why. The
// receiver needs to understand that per-entry framing, not just point a
// gob.Decoder at the raw connection. After writing, reads a single
// newline-terminated line back as whatever ack/response the listener
// sends (the response itself is assumed to be short text, not gob).
//
// Any write/read failure closes and discards the connection so the next
// Push call redials from scratch instead of reusing something
// known-broken — a dead connection isn't retried in place, the retry
// happens at the next checkpoint tick via a brand new dial.
//
// respLine is returned alongside a non-nil err too, whenever a read was
// attempted — e.g. if the listener closed the connection right after
// writing some bytes but before a trailing newline, those bytes still
// come back in respLine even though err reports the read as failed
// (bufio.ReadString returns its partial buffer on any error). Useful for
// seeing exactly what a misbehaving/rejecting listener actually sent
// instead of only "read response: EOF" with nothing to go on. Before a
// read is even attempted (dial/write failure), respLine is "".
func (p *PushConn) Push(payload []byte) (respLine string, err error) {
	if p.conn == nil {
		conn, err := net.DialTimeout("tcp", p.addr, 10*time.Second)
		if err != nil {
			return "", fmt.Errorf("checkpoint push (tcp): dial %s: %w", p.addr, err)
		}
		p.conn = conn
		p.r = bufio.NewReader(conn)

		if err := p.conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
			p.closeBroken()
			return "", fmt.Errorf("checkpoint push (tcp): set deadline: %w", err)
		}
		var nodeIDBytes [4]byte
		binary.BigEndian.PutUint32(nodeIDBytes[:], uint32(p.nodeID))
		if _, err := p.conn.Write(nodeIDBytes[:]); err != nil {
			p.closeBroken()
			return "", fmt.Errorf("checkpoint push (tcp): write node id handshake to %s: %w", p.addr, err)
		}
	}

	if err := p.conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		p.closeBroken()
		return "", fmt.Errorf("checkpoint push (tcp): set deadline: %w", err)
	}

	if _, err := p.conn.Write(payload); err != nil {
		p.closeBroken()
		return "", fmt.Errorf("checkpoint push (tcp): write payload to %s: %w", p.addr, err)
	}

	line, err := p.r.ReadString('\n')
	trimmed := strings.TrimRight(line, "\r\n")
	if err != nil {
		p.closeBroken()
		return trimmed, fmt.Errorf("checkpoint push (tcp): read response from %s: %w", p.addr, err)
	}
	return trimmed, nil
}

// closeBroken discards a connection that just failed a write or read —
// it's not reused, the next Push call dials a fresh one.
func (p *PushConn) closeBroken() {
	p.conn.Close()
	p.conn = nil
	p.r = nil
}

// Close closes the underlying connection, if one is currently open. Safe
// to call even if no connection was ever established.
func (p *PushConn) Close() error {
	if p.conn == nil {
		return nil
	}
	err := p.conn.Close()
	p.conn = nil
	p.r = nil
	return err
}
