package httpapi

import (
	"encoding/base64"
	"log"
	"net/http"
	"strings"
	"time"

	"equnix.asia/purwabaya/internal/replication"
)

// sessionMiddleware is a no-op passthrough unless session auth is enabled
// (s.sessionAuthEnabled, $PURWABAYA_SESSION_AUTH set on serve — see
// cmdServe): with it off, X-Session-Id isn't required or checked at all,
// requests go straight through — this is independent of whether
// s.sessionKey itself exists (it's always loaded/generated regardless,
// see cmdServe). This used to be an unconditional FR-18 presence check
// regardless of the feature; that requirement is now tied to the feature
// itself instead of always-on, per explicit instruction — "off" means no
// session mechanics at all, not merely "unverified".
//
// With session auth on: creating a new session (POST /session) stays
// exempt — a caller without a session yet needs it to get one. Replicated
// requests (forwarded between mainwall nodes, see
// replication.IsReplicated) are exempt too: they were already validated
// once by the primary, and the forwarding channel between nodes is its
// own trusted, private link, not something the original caller's session
// id is available to re-present. Every other request must carry a
// non-empty X-Session-Id header holding the *same base64-encoded
// RSA-OAEP ciphertext* the caller used when creating its session (not the
// plaintext id) — this middleware decrypts it fresh on every request
// (s.sessionKey.Decrypt) and only then checks whether the resulting
// plaintext is a session s.sessionStore currently considers valid
// (created via POST /session, not yet idle-timed-out — see
// sessionauth.Store); a valid match extends that session's idle timer
// (sliding expiry). The client doesn't need to re-encrypt per request —
// RSA-OAEP ciphertext isn't reused for anything else, so resending the
// exact same bytes used to create it is fine, purwabaya just decrypts it
// again each time rather than trusting a plaintext value straight off the
// wire.
func (s *Server) sessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.sessionAuthEnabled {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/api/v1/session" || replication.IsReplicated(r.Header) {
			next.ServeHTTP(w, r)
			return
		}
		encoded := strings.TrimSpace(r.Header.Get(replication.SessionHeader))
		if encoded == "" {
			writeErrorCode(w, http.StatusBadRequest, "ERR_SESSION_REQUIRED", "X-Session-Id header is required")
			return
		}
		ciphertext, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			writeErrorCode(w, http.StatusUnauthorized, "ERR_SESSION_INVALID", "X-Session-Id: invalid base64")
			return
		}
		plaintext, err := s.sessionKey.Decrypt(ciphertext)
		if err != nil {
			writeErrorCode(w, http.StatusUnauthorized, "ERR_SESSION_INVALID", "X-Session-Id: undecryptable")
			return
		}
		if !s.sessionStore.Touch(string(plaintext)) {
			writeErrorCode(w, http.StatusUnauthorized, "ERR_SESSION_INVALID", "session is unknown or expired, create a new one via POST /session")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// loggingMiddleware records every request — method, path, remote addr,
// session id, status, duration — to logger. This is the audit trail brief
// §9 asks for ("store the session id alongside every mutation"); it wraps
// outside sessionMiddleware so even a rejected (missing-session) request
// is logged. logger is never nil (New defaults to a stderr logger).
func loggingMiddleware(logger *log.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		sid := r.Header.Get(replication.SessionHeader)
		replicated := replication.IsReplicated(r.Header)
		logger.Printf("method=%s path=%s remote=%s session=%q replicated=%v status=%d duration=%s",
			r.Method, r.URL.Path, r.RemoteAddr, sid, replicated, rec.status, time.Since(start))
	})
}
