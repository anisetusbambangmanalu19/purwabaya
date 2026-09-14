// Package httpapi exposes the Manager's 10 functions as an HTTP JSON API
// (brief §8), guarded by real encrypted-session authentication via
// internal/sessionauth by default — downgraded to a no-op passthrough
// (X-Session-Id not required or checked at all, per §9's original
// presence-only posture) only when $PURWABAYA_SESSION_AUTH is set to
// 0/false/off/no (see cmdServe/sessionMiddleware) — and forwards every
// mutating call to configured replica(s) (§10).
package httpapi

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"

	"equnix.asia/purwabaya/internal/billing"
	"equnix.asia/purwabaya/internal/manager"
	"equnix.asia/purwabaya/internal/model"
	"equnix.asia/purwabaya/internal/nftx"
	"equnix.asia/purwabaya/internal/replication"
	"equnix.asia/purwabaya/internal/sessionauth"
)

type Server struct {
	mgr                *manager.Manager
	repl               replication.Replicator
	logger             *log.Logger
	mapping            *billing.RuleMapping
	billing            *billing.Counter
	checkpointPath     string
	checkpointLog      *billing.CheckpointLog
	checkpointTCP      *billing.PushConn
	sessionKey         *sessionauth.KeyPair
	sessionStore       *sessionauth.Store
	sessionAuthEnabled bool
	nodeID             int32
}

// New builds a Server. logger may be nil, in which case requests are
// logged to stderr (see auditlog.Open, which callers typically use to
// build this logger from --log-file). billingCounter is the ledger
// populated by the egress collect loop (dev plan Fase 1) — GET /billing
// reads from it. checkpointPath is the same file the billing checkpoint
// loop writes to and cmdServe restores from at startup — POST
// /billing/restore re-reads it on demand, always from this configured
// path rather than one supplied by the caller (the HTTP API never takes
// an arbitrary filesystem path from a request body). checkpointLog and
// checkpointTCP mirror cmdServe's own StartCheckpointLoop wiring — POST
// /billing/checkpoint triggers a checkpoint on demand through the exact
// same *billing.CheckpointLog and *billing.PushConn the background ticker
// uses (the persistent TCP connection to Caraka Cloud is shared, not
// redialed per trigger), so a manual trigger and a scheduled tick behave
// identically. checkpointLog is nil when cmdServe couldn't open the
// checkpoint file (checkpointing disabled for this run); checkpointTCP is
// nil when --checkpoint-tcp-addr is empty (push disabled); either nil
// case is handled by the callee (billing.Counter.Checkpoint), not
// specially here. sessionKey is
// always non-nil (cmdServe loads/generates it unconditionally).
// sessionAuthEnabled ($PURWABAYA_SESSION_AUTH — see cmdServe, on by
// default) is the separate toggle for whether sessionMiddleware/
// handleNewSession actually enforce/use sessionKey against incoming
// requests; with it false, X-Session-Id isn't required or checked at
// all, even though the key itself exists. nodeID (see --node-id) is
// echoed back in plain, in
// the POST /session response (see handleNewSession) — same value
// billing.PushConn sends as a raw 4-byte prefix on every checkpoint TCP
// push, so the caller can correlate this node's identity without waiting
// for its first checkpoint.
func New(mgr *manager.Manager, repl replication.Replicator, logger *log.Logger, billingCounter *billing.Counter, checkpointPath string, checkpointLog *billing.CheckpointLog, checkpointTCP *billing.PushConn, sessionKey *sessionauth.KeyPair, sessionStore *sessionauth.Store, sessionAuthEnabled bool, nodeID int32) *Server {
	if logger == nil {
		logger = log.New(os.Stderr, "", log.LstdFlags)
	}
	s := &Server{mgr: mgr, repl: repl, logger: logger, mapping: billing.NewRuleMapping(), billing: billingCounter, checkpointPath: checkpointPath, checkpointLog: checkpointLog, checkpointTCP: checkpointTCP, sessionKey: sessionKey, sessionStore: sessionStore, sessionAuthEnabled: sessionAuthEnabled, nodeID: nodeID}
	s.rebuildMapping()
	return s
}

// rebuildMapping repopulates the sequence -> rule handle mapping from live
// nftables state on startup. The mapping is in-memory only, so without
// this a restarted serve would 404 any deassign for an assignment created
// before the restart, even though the assignment itself is still live in
// the kernel ruleset — the mapping just forgot about it. A load failure
// here (e.g. nft not ready yet) is logged, not fatal, same as the billing
// checkpoint restore.
//
// Uses LoadHandles (one bulk `nft -j list table` pass) rather than calling
// storeRuleMapping/FindAssignmentHandle per assignment — the latter would
// re-list the whole ruleset once per assignment, N+1 `nft` invocations at
// startup instead of 2, for state that's all sitting in one JSON payload
// already.
func (s *Server) rebuildMapping() {
	st, err := nftx.LoadState()
	if err != nil {
		s.logger.Printf("rebuild rule mapping: load state: %v", err)
		return
	}
	h, err := nftx.LoadHandles()
	if err != nil {
		s.logger.Printf("rebuild rule mapping: load handles: %v", err)
		return
	}
	for _, a := range st.Assignments {
		if handle := h.ByAssignment[a.ID].DNAT; handle != 0 {
			s.storeRuleMappingHandle(a.ID, a.UserID, handle)
		}
	}
}

// storeRuleMapping records the sequence -> rule handle mapping for a just
// -created assignment (dev plan §2.1/§2.3). The handle is re-read from the
// live ruleset right after apply, since Apply itself doesn't return one;
// it's best-effort (a lookup failure just means no mapping is stored) and
// only ever informational — see FindAssignmentHandle's doc comment for
// why this stored handle still isn't relied on for the deassign path.
func (s *Server) storeRuleMapping(sequence int32, userID int32) {
	handle, ok, err := nftx.FindAssignmentHandle(sequence)
	if err != nil || !ok {
		return
	}
	s.storeRuleMappingHandle(sequence, userID, handle)
}

// storeRuleMappingHandle is the shared tail end of storeRuleMapping (single
// freshly-created assignment, handle looked up on demand) and rebuildMapping
// (many pre-existing assignments, handles already loaded in bulk).
func (s *Server) storeRuleMappingHandle(sequence int32, userID int32, handle uint64) {
	s.mapping.Store(uint64(sequence), billing.RuleHandle{
		UserID: userID,
		Table:  nftx.NatTable,
		Chain:  "prerouting",
		Handle: handle,
	})
}

// assignResponse builds the JSON body for an assign endpoint: sequence
// (dev plan §4 — replaces "id" for assign responses), plus dry-run fields
// when dryRunPath is non-empty.
func assignResponse(sequence uint64, dryRunPath string) map[string]any {
	return withDryRun(map[string]any{"sequence": sequence}, dryRunPath)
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
	mux.HandleFunc("POST /api/v1/session", s.handleNewSession)
	mux.HandleFunc("GET /api/v1/sync-status", s.handleSyncStatus)
	mux.HandleFunc("POST /api/v1/resync", s.handleResync)
	mux.HandleFunc("GET /api/v1/billing", s.handleGetBilling)
	mux.HandleFunc("POST /api/v1/billing/restore", s.handleBillingRestore)
	mux.HandleFunc("POST /api/v1/billing/checkpoint", s.handleBillingCheckpoint)

	return loggingMiddleware(s.logger, s.sessionMiddleware(mux))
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

// withDryRun adds dry_run/dry_run_path to resp when dryRunPath is
// non-empty — in dry-run mode nothing was applied, so resp's other fields
// (id/sequence/status) only describe what *would* happen.
func withDryRun(resp map[string]any, dryRunPath string) map[string]any {
	if dryRunPath != "" {
		resp["dry_run"] = true
		resp["dry_run_path"] = dryRunPath
	}
	return resp
}

// mutationResponse builds the JSON body for a create-style endpoint
// (whitelist/blacklist): the generated id, plus dry-run fields.
func mutationResponse(id int32, dryRunPath string) map[string]any {
	return withDryRun(map[string]any{"id": id}, dryRunPath)
}

func statusResponse(dryRunPath string) map[string]any {
	return withDryRun(map[string]any{"status": "ok"}, dryRunPath)
}

// --- Assignment ---

// assignRequest is shared by all three assign endpoints. public_port,
// local_port, and proto are only meaningful for /assign/port — host-block
// and host-passthru ignore them (a public IP is either host-dedicated or
// a set of port assignments, never both, per BR-08).
type assignRequest struct {
	PublicIP   string `json:"public_ip"`
	PublicPort int    `json:"public_port,omitempty"`
	LocalIP    string `json:"local_ip"`
	LocalPort  int    `json:"local_port,omitempty"`
	Proto      string `json:"proto,omitempty"`
	UserID     int32  `json:"user_id"`
	DryRun     bool   `json:"dry_run,omitempty"`
}

func (s *Server) handleAssignHostBlock(w http.ResponseWriter, r *http.Request) {
	var req assignRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id, dryRunPath, err := s.mgr.AssignHostBlockWithID(replicaAssignedID(r), req.PublicIP, req.LocalIP, req.UserID, req.DryRun)
	if err != nil {
		writeError(w, err)
		return
	}
	if dryRunPath == "" {
		s.storeRuleMapping(id, req.UserID)
		if err := s.replicate(r, "POST", "/api/v1/assign/host-block", req, id); err != nil {
			writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusCreated, assignResponse(uint64(id), dryRunPath))
}

func (s *Server) handleAssignHostPassthru(w http.ResponseWriter, r *http.Request) {
	var req assignRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id, dryRunPath, err := s.mgr.AssignHostPassthruWithID(replicaAssignedID(r), req.PublicIP, req.LocalIP, req.UserID, req.DryRun)
	if err != nil {
		writeError(w, err)
		return
	}
	if dryRunPath == "" {
		s.storeRuleMapping(id, req.UserID)
		if err := s.replicate(r, "POST", "/api/v1/assign/host-passthru", req, id); err != nil {
			writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusCreated, assignResponse(uint64(id), dryRunPath))
}

func (s *Server) handleAssignPort(w http.ResponseWriter, r *http.Request) {
	var req assignRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id, dryRunPath, err := s.mgr.AssignPortWithID(replicaAssignedID(r), req.PublicIP, req.PublicPort, req.LocalIP, req.LocalPort, req.Proto, req.UserID, req.DryRun)
	if err != nil {
		writeError(w, err)
		return
	}
	if dryRunPath == "" {
		s.storeRuleMapping(id, req.UserID)
		if err := s.replicate(r, "POST", "/api/v1/assign/port", req, id); err != nil {
			writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusCreated, assignResponse(uint64(id), dryRunPath))
}

// --- Deassignment ---

type deassignRequest struct {
	Sequence uint64 `json:"sequence"`
	DryRun   bool   `json:"dry_run,omitempty"`
}

func (s *Server) handleDeassign(w http.ResponseWriter, r *http.Request) {
	var req deassignRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	// dev plan §2.2/§2.3: resolve the sequence through RuleMapping before
	// doing anything else. The stored RuleHandle itself isn't used to
	// locate/delete the rule (see storeRuleMapping / FindAssignmentHandle
	// for why it's treated as informational only), this lookup is the
	// existence/audit check the plan calls for.
	if _, ok := s.mapping.Get(req.Sequence); !ok {
		writeErrorCode(w, http.StatusNotFound, "ERR_NOT_FOUND", fmt.Sprintf("sequence %d not found", req.Sequence))
		return
	}

	cascaded, dryRunPath, err := s.mgr.Deassign(int32(req.Sequence), req.DryRun)
	if err != nil {
		writeError(w, err)
		return
	}
	if dryRunPath == "" {
		s.mapping.Delete(req.Sequence)
		if err := s.replicate(r, "POST", "/api/v1/deassign", req, 0); err != nil {
			writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
			return
		}
	}
	resp := statusResponse(dryRunPath)
	resp["cascaded"] = cascaded
	writeJSON(w, http.StatusOK, resp)
}

// --- Firewall policy ---

type aclRequest struct {
	PublicIP string `json:"public_ip"`
	SourceIP string `json:"source_ip"`
	Port     int    `json:"port"`
	Force    bool   `json:"force"`
	DryRun   bool   `json:"dry_run,omitempty"`
}

func (s *Server) handleWhitelist(w http.ResponseWriter, r *http.Request) {
	var req aclRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id, dryRunPath, err := s.mgr.WhitelistWithID(replicaAssignedID(r), req.PublicIP, req.SourceIP, req.Port, req.Force, req.DryRun)
	if err != nil {
		writeError(w, err)
		return
	}
	if dryRunPath == "" {
		if err := s.replicate(r, "POST", "/api/v1/firewall/whitelist", req, id); err != nil {
			writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusCreated, mutationResponse(id, dryRunPath))
}

func (s *Server) handleBlacklist(w http.ResponseWriter, r *http.Request) {
	var req aclRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	id, dryRunPath, err := s.mgr.BlacklistWithID(replicaAssignedID(r), req.PublicIP, req.SourceIP, req.Port, req.Force, req.DryRun)
	if err != nil {
		writeError(w, err)
		return
	}
	if dryRunPath == "" {
		if err := s.replicate(r, "POST", "/api/v1/firewall/blacklist", req, id); err != nil {
			writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusCreated, mutationResponse(id, dryRunPath))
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

// --- Billing (dev plan §4) ---

type billingSummary struct {
	UserID      int32  `json:"user_id"`
	BytesEgress uint64 `json:"bytes_egress"`
}

// handleGetBilling reports egress since the last checkpoint per
// user_id, aggregated from billing.Counter's records (dev plan §4:
// "Report berbasis akumulasi per user_id, agregasi dari []EgressRecord").
// Not a lifetime total — Counter.Checkpoint resets each assignment's
// kernel counter to zero right after snapshotting it, so this reflects
// the current period only; the full history lives in the append-only
// checkpoint log (see internal/billing/checkpoint.go). A user_id with
// more than one assignment (e.g. same public IP, different ports) has
// its assignments summed into a single total here. An optional
// ?user_id=N query narrows the report to just that user.
func (s *Server) handleGetBilling(w http.ResponseWriter, r *http.Request) {
	var filterUserID int32
	hasFilter := false
	if v := r.URL.Query().Get("user_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			writeErrorCode(w, http.StatusBadRequest, "ERR_INVALID_PARAM", "invalid user_id: "+v)
			return
		}
		filterUserID = int32(n)
		hasFilter = true
	}

	totals := map[int32]uint64{}
	for _, rec := range s.billing.Records() {
		if hasFilter && rec.UserID != filterUserID {
			continue
		}
		totals[rec.UserID] += rec.BytesEgress
	}

	userIDs := make([]int32, 0, len(totals))
	for uid := range totals {
		userIDs = append(userIDs, uid)
	}
	sort.Slice(userIDs, func(i, j int) bool { return userIDs[i] < userIDs[j] })

	out := make([]billingSummary, 0, len(userIDs))
	for _, uid := range userIDs {
		out = append(out, billingSummary{UserID: uid, BytesEgress: totals[uid]})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleBillingRestore re-reads the billing checkpoint file at the
// server's configured --checkpoint-path on demand — the same file
// cmdServe already restores from once, automatically, at startup
// (billingCounter.Restore). This replaces the in-memory ledger wholesale
// with whatever's in the file (not a merge), so anything accumulated in
// memory since the last checkpoint write is lost if it wasn't checkpointed
// yet — a deliberate, caller-triggered action, not something done lightly.
func (s *Server) handleBillingRestore(w http.ResponseWriter, r *http.Request) {
	if err := s.billing.Restore(s.checkpointPath); err != nil {
		writeErrorCode(w, http.StatusInternalServerError, "ERR_INTERNAL", "restore checkpoint: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, statusResponse(""))
}

// handleBillingCheckpoint triggers a checkpoint on demand — the exact
// same Counter.Checkpoint call the background loop makes every
// --checkpoint-interval tick: append a snapshot to the checkpoint log,
// unconditionally reset every snapshotted assignment's kernel egress
// counter to zero, then, if --checkpoint-tcp-addr is set, push everything
// currently pending in the checkpoint file there over the persistent TCP
// connection (see billing.PushConn.Push) — on success the file is
// cleared, on failure it's left alone and retried alongside the next
// tick. Exists so a manual
// trigger doesn't require waiting out the full interval. Returns
// ERR_INTERNAL if checkpointing is disabled for this run (the checkpoint
// file couldn't be opened at startup — see cmdServe).
func (s *Server) handleBillingCheckpoint(w http.ResponseWriter, r *http.Request) {
	if s.checkpointLog == nil {
		writeErrorCode(w, http.StatusInternalServerError, "ERR_INTERNAL", "checkpointing is disabled for this run")
		return
	}
	if err := s.billing.Checkpoint(s.checkpointLog, s.checkpointTCP); err != nil {
		writeErrorCode(w, http.StatusInternalServerError, "ERR_INTERNAL", "checkpoint: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, statusResponse(""))
}

// --- Rate limiting & logging ---

type rateLimitRequest struct {
	PublicIP string `json:"public_ip"`
	Rate     int    `json:"rate"`
	Burst    int    `json:"burst"`
	DryRun   bool   `json:"dry_run,omitempty"`
}

func (s *Server) handleSetRateLimit(w http.ResponseWriter, r *http.Request) {
	var req rateLimitRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	dryRunPath, err := s.mgr.SetRateLimit(req.PublicIP, req.Rate, req.Burst, req.DryRun)
	if err != nil {
		writeError(w, err)
		return
	}
	if dryRunPath == "" {
		if err := s.replicate(r, "POST", "/api/v1/rate-limit", req, 0); err != nil {
			writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, statusResponse(dryRunPath))
}

type loggingRequest struct {
	PublicIP string `json:"public_ip"`
	Enabled  bool   `json:"enabled"`
	DryRun   bool   `json:"dry_run,omitempty"`
}

func (s *Server) handleEnableLogging(w http.ResponseWriter, r *http.Request) {
	var req loggingRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	dryRunPath, err := s.mgr.EnableLogging(req.PublicIP, req.Enabled, req.DryRun)
	if err != nil {
		writeError(w, err)
		return
	}
	if dryRunPath == "" {
		if err := s.replicate(r, "POST", "/api/v1/logging", req, 0); err != nil {
			writeErrorCode(w, http.StatusBadGateway, "ERR_REPLICA_SYNC", err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, statusResponse(dryRunPath))
}

// --- Session (FR-19, extended by internal/sessionauth when
// $PURWABAYA_SESSION_AUTH is set — see cmdServe) ---

type newSessionRequest struct {
	EncryptedSession string `json:"encrypted_session"`
}

// sessionPayload is the JSON plaintext underneath encrypted_session once
// RSA-OAEP decrypted. json tags match the real Caraka Cloud client's wire
// format (snake_case: session_id) — encoding/json's default field-name
// matching is case-insensitive but not underscore-insensitive, so
// without this tag a snake_case payload silently decodes to an empty
// SessionID instead of erroring, which then fails the "empty SessionID"
// check below with no hint that the real problem was field naming.
type sessionPayload struct {
	SessionID string `json:"session_id"`
}

// handleNewSession behaves differently depending on whether session
// auth is enabled (s.sessionAuthEnabled):
//
//   - Disabled (default): a convenience generator only — per FR-18/§9
//     there is no identity behind a session id in this mode, so a random
//     opaque token is sufficient. No request body needed.
//   - Enabled: the caller picks its own session id, JSON-marshals it as
//     sessionPayload, encrypts that with purwabaya's public key
//     (RSA-OAEP/SHA-256, obtained by whatever means — see
//     internal/sessionauth's package doc comment), and POSTs the
//     base64-encoded ciphertext as encrypted_session. purwabaya decrypts
//     it with the matching private key and registers SessionID in
//     s.sessionStore as valid for sessionauth.DefaultTimeout — sliding,
//     see sessionMiddleware. The caller then presents that *same base64
//     ciphertext* (not the plaintext id) via the ordinary X-Session-Id
//     header on every subsequent request; sessionMiddleware decrypts it
//     again each time rather than trusting a plaintext value straight
//     off the wire.
func (s *Server) handleNewSession(w http.ResponseWriter, r *http.Request) {
	if !s.sessionAuthEnabled {
		var buf [16]byte
		if _, err := rand.Read(buf[:]); err != nil {
			writeErrorCode(w, http.StatusInternalServerError, "ERR_INTERNAL", "generate session id: "+err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]string{"session_id": "sess-" + hex.EncodeToString(buf[:])})
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeErrorCode(w, http.StatusBadRequest, "ERR_BAD_JSON", "read request body: "+err.Error())
		return
	}
	r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(body))

	var req newSessionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.EncryptedSession == "" {
		writeErrorCode(w, http.StatusBadRequest, "ERR_INVALID_PARAM", "encrypted_session is required")
		return
	}
	ciphertext, err := base64.StdEncoding.DecodeString(req.EncryptedSession)
	if err != nil {
		writeErrorCode(w, http.StatusBadRequest, "ERR_INVALID_PARAM", "encrypted_session: invalid base64: "+err.Error())
		return
	}
	plaintext, err := s.sessionKey.Decrypt(ciphertext)
	if err != nil {
		writeErrorCode(w, http.StatusBadRequest, "ERR_INVALID_PARAM", "encrypted_session: "+err.Error())
		return
	}
	var payload sessionPayload
	if err := json.Unmarshal(plaintext, &payload); err != nil {
		writeErrorCode(w, http.StatusBadRequest, "ERR_INVALID_PARAM", "encrypted_session: decrypted payload is not valid JSON: "+err.Error())
		return
	}
	if payload.SessionID == "" {
		writeErrorCode(w, http.StatusBadRequest, "ERR_INVALID_PARAM", "encrypted_session: decrypted payload has an empty SessionID")
		return
	}
	resp := statusResponse("")
	// Echo NodeID back in plain so the caller can confirm this node's
	// identity right away instead of waiting for the first checkpoint
	// push to see NodeID show up.
	resp["node_id"] = s.nodeID
	s.sessionStore.Add(payload.SessionID)
	writeJSON(w, http.StatusCreated, resp)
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
	writeJSON(w, http.StatusOK, statusResponse(""))
}
