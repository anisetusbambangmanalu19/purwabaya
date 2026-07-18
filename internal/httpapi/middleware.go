package httpapi

import (
	"net/http"
	"strings"

	"equnix.asia/nftool/internal/replication"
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
