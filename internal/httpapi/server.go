// Package httpapi exposes the Manager's 10 functions as an HTTP JSON API
// (brief §8), guarded by a lightweight session-id-presence check (§9), and
// forwards every mutating call to configured replica(s) (§10).
package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"equnix.asia/nftool/internal/manager"
	"equnix.asia/nftool/internal/model"
	"equnix.asia/nftool/internal/replication"
)

type Server struct {
	mgr  *manager.Manager
	repl replication.Replicator
}

func New(mgr *manager.Manager, repl replication.Replicator) *Server {
	return &Server{mgr: mgr, repl: repl}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/assign/host-block", s.handleAssignHostBlock)
	mux.HandleFunc("POST /api/v1/assign/host-passthru", s.handleAssignHostPassthru)
	mux.HandleFunc("POST /api/v1/assign/port", s.handleAssignPort)
	mux.HandleFunc("POST /api/v1/deassign", s.handleDeassign)
	mux.HandleFunc("POST /api/v1/firewall/whitelist", s.handleWhitelist)
	mux.HandleFunc("POST /api/v1/firewall/blacklist", s.handleBlacklist)
	mux.HandleFunc("GET /api/v1/firewall", s.handleGetFirewallList)
	mux.HandleFunc("GET /api/v1/assigned", s.handleGetAssignedIPs)
	mux.HandleFunc("POST /api/v1/rate-limit", s.handleSetRateLimit)
	mux.HandleFunc("POST /api/v1/logging", s.handleEnableLogging)
	mux.HandleFunc("POST /api/v1/session", s.handleMintSession)
	mux.HandleFunc("GET /api/v1/sync-status", s.handleSyncStatus)
	mux.HandleFunc("POST /api/v1/resync", s.handleResync)

	return sessionMiddleware(mux)
}

// replicate forwards a mutation to configured peers, unless this request
// is itself the result of a replication forward (FR-21: no re-forwarding).
// assignedID is 0 for operations with no generated ID (deassign already
// carries its target id in the body; rate-limit/logging have none); for
// create operations it's the ID the primary just generated, forwarded as
// a header (see replication.Operation.AssignedID) rather than a body
// field — callers never send or see an "id" in the request, only in the
// response. Returns a non-nil error only in strict mode, when a peer
// rejected or failed to apply the operation — the caller maps that to 502.
func (s *Server) replicate(r *http.Request, method, path string, body any, assignedID int32) error {
	if replication.IsReplicated(r.Header) {
		return nil
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return s.repl.Push(replication.Operation{
		Method:     method,
		Path:       path,
		Body:       buf,
		SessionID:  r.Header.Get(replication.SessionHeader),
		AssignedID: assignedID,
	})
}

// replicaAssignedID returns the ID to apply for a create operation: the
// header-carried ID if this request arrived via replication (FR-20), or 0
// to let the Manager mint a fresh one for a normal caller.
func replicaAssignedID(r *http.Request) int32 {
	if !replication.IsReplicated(r.Header) {
		return 0
	}
	id, _ := replication.AssignedIDFromHeader(r.Header)
	return id
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeErrorCode(w, http.StatusBadRequest, "ERR_BAD_JSON", "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

// --- Assignment ---

type assignHostRequest struct {
	PublicIP string `json:"public_ip"`
	LocalIP  string `json:"local_ip"`
}

func (s *Server) handleAssignHostBlock(w http.ResponseWriter, r *http.Request) {
	var req assignHostRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id, err := s.mgr.AssignHostBlockWithID(replicaAssignedID(r), req.PublicIP, req.LocalIP)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.replicate(r, "POST", "/api/v1/assign/host-block", req, id); err != nil {
		writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (s *Server) handleAssignHostPassthru(w http.ResponseWriter, r *http.Request) {
	var req assignHostRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id, err := s.mgr.AssignHostPassthruWithID(replicaAssignedID(r), req.PublicIP, req.LocalIP)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.replicate(r, "POST", "/api/v1/assign/host-passthru", req, id); err != nil {
		writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

type assignPortRequest struct {
	PublicIP   string `json:"public_ip"`
	PublicPort int    `json:"public_port"`
	LocalIP    string `json:"local_ip"`
	LocalPort  int    `json:"local_port"`
	Proto      string `json:"proto"`
}

func (s *Server) handleAssignPort(w http.ResponseWriter, r *http.Request) {
	var req assignPortRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id, err := s.mgr.AssignPortWithID(replicaAssignedID(r), req.PublicIP, req.PublicPort, req.LocalIP, req.LocalPort, req.Proto)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.replicate(r, "POST", "/api/v1/assign/port", req, id); err != nil {
		writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

// --- Deassignment ---

type deassignRequest struct {
	ID int32 `json:"id"`
}

func (s *Server) handleDeassign(w http.ResponseWriter, r *http.Request) {
	var req deassignRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	cascaded, err := s.mgr.Deassign(req.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.replicate(r, "POST", "/api/v1/deassign", req, 0); err != nil {
		writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "cascaded": cascaded})
}

// --- Firewall policy ---

type aclRequest struct {
	PublicIP string `json:"public_ip"`
	SourceIP string `json:"source_ip"`
	Port     int    `json:"port"`
	Force    bool   `json:"force"`
}

func (s *Server) handleWhitelist(w http.ResponseWriter, r *http.Request) {
	var req aclRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id, err := s.mgr.WhitelistWithID(replicaAssignedID(r), req.PublicIP, req.SourceIP, req.Port, req.Force)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.replicate(r, "POST", "/api/v1/firewall/whitelist", req, id); err != nil {
		writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (s *Server) handleBlacklist(w http.ResponseWriter, r *http.Request) {
	var req aclRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id, err := s.mgr.BlacklistWithID(replicaAssignedID(r), req.PublicIP, req.SourceIP, req.Port, req.Force)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.replicate(r, "POST", "/api/v1/firewall/blacklist", req, id); err != nil {
		writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

func (s *Server) handleGetFirewallList(w http.ResponseWriter, r *http.Request) {
	publicIP := r.URL.Query().Get("public_ip")
	entries, err := s.mgr.GetFirewallList(publicIP)
	if err != nil {
		writeError(w, err)
		return
	}
	if entries == nil {
		entries = []model.ACLEntry{}
	}
	writeJSON(w, http.StatusOK, entries)
}

func (s *Server) handleGetAssignedIPs(w http.ResponseWriter, r *http.Request) {
	summaries, err := s.mgr.GetAssignedIPs()
	if err != nil {
		writeError(w, err)
		return
	}
	if summaries == nil {
		summaries = []model.AssignedIPSummary{}
	}
	writeJSON(w, http.StatusOK, summaries)
}

// --- Rate limiting & logging ---

type rateLimitRequest struct {
	PublicIP string `json:"public_ip"`
	Rate     int    `json:"rate"`
	Burst    int    `json:"burst"`
}

func (s *Server) handleSetRateLimit(w http.ResponseWriter, r *http.Request) {
	var req rateLimitRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.mgr.SetRateLimit(req.PublicIP, req.Rate, req.Burst); err != nil {
		writeError(w, err)
		return
	}
	if err := s.replicate(r, "POST", "/api/v1/rate-limit", req, 0); err != nil {
		writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type loggingRequest struct {
	PublicIP string `json:"public_ip"`
	Enabled  bool   `json:"enabled"`
}

func (s *Server) handleEnableLogging(w http.ResponseWriter, r *http.Request) {
	var req loggingRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.mgr.EnableLogging(req.PublicIP, req.Enabled); err != nil {
		writeError(w, err)
		return
	}
	if err := s.replicate(r, "POST", "/api/v1/logging", req, 0); err != nil {
		writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// --- Session (FR-19) ---

// handleMintSession is a convenience generator only — per FR-18/§9 there is
// no identity behind a session id, so a random opaque token is sufficient.
func (s *Server) handleMintSession(w http.ResponseWriter, r *http.Request) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		writeErrorCode(w, http.StatusInternalServerError, "ERR_INTERNAL", "generate session id: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"session_id": "sess-" + hex.EncodeToString(buf[:])})
}

// --- Replication status (FR-22) ---

func (s *Server) handleSyncStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.repl.ListPending())
}

type resyncRequest struct {
	Replica string `json:"replica"`
}

func (s *Server) handleResync(w http.ResponseWriter, r *http.Request) {
	var req resyncRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.repl.Resync(req.Replica); err != nil {
		writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
