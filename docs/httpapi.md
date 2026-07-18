# equnix.asia/nftool/internal/httpapi

```text
package httpapi // import "equnix.asia/nftool/internal/httpapi"

Package httpapi exposes the Manager's 10 functions as an HTTP JSON API (brief
§8), guarded by a lightweight session-id-presence check (§9), and forwards every
mutating call to configured replica(s) (§10).

TYPES

type Server struct {
	// Has unexported fields.
}

func New(mgr *manager.Manager, repl replication.Replicator) *Server

func (s *Server) Handler() http.Handler

```
