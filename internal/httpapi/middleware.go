package httpapi

import (
	"log"
	"net/http"
	"strings"
	"time"

	"equnix.asia/purwabaya/internal/replication"
)

// sessionMiddleware enforces FR-18: every request must carry a non-empty
// X-Session-Id header. It does not look up or validate the session
// against any identity store — real access control is network-level
// (brief §9/BR-07). The session-mint endpoint itself is exempt, since a
// caller asking for a fresh ID doesn't have one yet.
func sessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/session" {
			next.ServeHTTP(w, r)
			return
		}
		sid := strings.TrimSpace(r.Header.Get(replication.SessionHeader))
		if sid == "" {
			writeErrorCode(w, http.StatusBadRequest, "ERR_SESSION_REQUIRED", "X-Session-Id header is required")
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
