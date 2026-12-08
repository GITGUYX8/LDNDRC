package httpapi

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/ldndrc/control-panel/internal/auth"
	"github.com/ldndrc/control-panel/internal/httpx"
	"github.com/ldndrc/control-panel/internal/nodes"
)

// PollResponse is the wire contract for GET /api/nodes/{id}: the joining
// laptop polls this shape for every lifecycle status. Optional fields are
// omitted so pending/denied answers stay small.
type PollResponse struct {
	Status        nodes.Status `json:"status"`
	Reason        string       `json:"reason,omitempty"`
	Role          nodes.Role   `json:"role,omitempty"`
	NodeName      string       `json:"node_name,omitempty"`
	K3sURL        string       `json:"k3s_url,omitempty"`
	K3sToken      string       `json:"k3s_token,omitempty"`
	Image         string       `json:"image,omitempty"`
	Registry      string       `json:"registry,omitempty"`
	CanPull       bool         `json:"can_pull,omitempty"`
	QueuePosition int          `json:"queue_position,omitempty"`
}

type nodeStatus struct {
	ID     string       `json:"id"`
	Status nodes.Status `json:"status"`
}

type nodeStatusRole struct {
	ID     string       `json:"id"`
	Status nodes.Status `json:"status"`
	Role   nodes.Role   `json:"role"`
}

type nodePullStatus struct {
	ID   string          `json:"id"`
	Pull nodes.PullState `json:"pull"`
}

type nodeResources struct {
	ID        string                `json:"id"`
	Resources []nodes.ResourceCheck `json:"resources"`
}

type nodesEnvelope struct {
	Nodes []nodes.Node `json:"nodes"`
}

func (a *api) nodeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/nodes/register", a.nodeRegister)
	mux.HandleFunc("GET /api/nodes/{id}", a.nodePoll)
	mux.HandleFunc("GET /api/nodes", a.requireRole(auth.OperatorRole, a.nodeList))
	mux.HandleFunc("POST /api/nodes/{id}/approve", a.requireRole(auth.OperatorRole, a.nodeApprove))
	mux.HandleFunc("POST /api/nodes/{id}/reject", a.requireRole(auth.OperatorRole, a.nodeReject))
	mux.HandleFunc("POST /api/nodes/{id}/deny", a.requireRole(auth.OperatorRole, a.nodeDeny))
	mux.HandleFunc("POST /api/nodes/{id}/diagnostics", a.nodeDiagnostics)
	mux.HandleFunc("POST /api/nodes/{id}/confirm-join", a.nodeConfirmJoin)
	mux.HandleFunc("POST /api/nodes/{id}/resources", a.nodeResources)
	mux.HandleFunc("POST /api/nodes/{id}/pull-status", a.nodePullStatus)
}

// nodeRegister is the public first contact from a joining laptop.
func (a *api) nodeRegister(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hostname string  `json:"hostname"`
		OS       string  `json:"os"`
		Arch     string  `json:"arch"`
		CPU      int     `json:"cpu"`
		RAMGB    float64 `json:"ram_gb"`
		GPU      string  `json:"gpu"`
		JoinKey  string  `json:"join_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, httpError(http.StatusBadRequest, "invalid body", err))
		return
	}
	if a.joinKey != "" && req.JoinKey != a.joinKey {
		writeErr(w, httpError(http.StatusForbidden, "invalid join key", nil))
		return
	}
	if !a.limiter.allow(httpx.ClientIP(r)) {
		writeErr(w, httpError(http.StatusTooManyRequests, "rate limit exceeded", nil))
		return
	}
	node, created, err := a.nodeStore.Register(req.Hostname, req.OS, req.Arch, req.CPU, req.RAMGB, req.GPU)
	if err != nil {
		if errors.Is(err, nodes.ErrInvalidInput) {
			writeErr(w, err)
			return
		}
		log.Printf("node register failed: %v", err)
		writeErr(w, httpError(http.StatusInternalServerError, "registration failed", err))
		return
	}
	if created && a.autoApprove {
		node, err = a.nodeStore.Approve(node.ID)
		if err != nil {
			log.Printf("node auto-approve failed: %v", err)
		}
	}
	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}
	httpx.WriteJSON(w, status, nodeStatus{ID: node.ID, Status: node.Status})
}

// nodePoll answers a joining laptop. Auth is knowledge of the node id (same
// model as diagnostics): the machine has no cluster identity yet.
func (a *api) nodePoll(w http.ResponseWriter, r *http.Request) {
	node, err := a.nodeStore.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, httpError(http.StatusNotFound, "unknown node id", err))
		return
	}
	if changed, err := a.nodeStore.ExpireIfElapsed(node.ID, time.Now()); err == nil && changed {
		node.Status = nodes.StatusExpired
	}

	if node.Status == nodes.StatusApproved {
		// Guest-admitted machines join browser-only: they never receive
		// k3s credentials and do not pull the session image, so the poll
		// answers with the role only.
		if node.Role == nodes.RoleGuest {
			httpx.WriteJSON(w, http.StatusOK, PollResponse{
				Status: node.Status, Role: node.Role, NodeName: node.NodeName,
			})
			return
		}
		if a.minter == nil {
			writeErr(w, httpError(http.StatusServiceUnavailable, "join service unavailable", nil))
			return
		}
		if a.joinURL == "" {
			writeErr(w, httpError(http.StatusServiceUnavailable, "join URL not configured", nil))
			return
		}
		// Token policy lives in the store: ClaimJoin serves the stored
		// token while it is fresh and mints a new one otherwise, so
		// re-polls after a missed minting response still yield
		// credentials.
		token, err := a.nodeStore.ClaimJoin(r.Context(), node.ID, a.minter)
		if err != nil {
			log.Printf("claim join token failed for %s: %v", node.NodeName, err)
			writeErr(w, httpError(http.StatusInternalServerError, "token mint failed", err))
			return
		}
		canPull, queuePosition := a.pullGate(node.ID)
		httpx.WriteJSON(w, http.StatusOK, PollResponse{
			Status:        node.Status,
			Role:          node.Role,
			NodeName:      node.NodeName,
			K3sURL:        a.joinURL,
			K3sToken:      token,
			Image:         a.sessionImage,
			Registry:      a.registryURL,
			CanPull:       canPull,
			QueuePosition: queuePosition,
		})
		return
	}

	// Every other status gets the same pre-pull turn info: joined nodes
	// re-running the join script still need the image fields, and the
	// extra fields are harmless for pending/denied/expired.
	canPull, queuePosition := a.pullGate(node.ID)
	httpx.WriteJSON(w, http.StatusOK, PollResponse{
		Status:        node.Status,
		Reason:        node.Reason,
		Role:          node.Role,
		NodeName:      node.NodeName,
		Image:         a.sessionImage,
		Registry:      a.registryURL,
		CanPull:       canPull,
		QueuePosition: queuePosition,
	})
}

func (a *api) nodeList(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, nodesEnvelope{a.nodeStore.List()})
}

func (a *api) nodeApprove(w http.ResponseWriter, r *http.Request) {
	node, err := a.nodeStore.Approve(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, nodeStatus{ID: node.ID, Status: node.Status})
}

func (a *api) nodeReject(w http.ResponseWriter, r *http.Request) {
	node, err := a.nodeStore.AdmitAsGuest(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, nodeStatusRole{ID: node.ID, Status: node.Status, Role: node.Role})
}

func (a *api) nodeDeny(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	node, err := a.nodeStore.Deny(r.PathValue("id"), req.Reason)
	if err != nil {
		writeErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, nodeStatus{ID: node.ID, Status: node.Status})
}

// nodeDiagnostics stores a laptop-uploaded bundle. Auth is knowledge of the
// node id (same model as the poll endpoint): bundles carry no secrets by
// construction, and the id is unguessable enough for LAN.
func (a *api) nodeDiagnostics(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, nodes.MaxDiagnosticsBytes)
	if err := a.nodeStore.SaveDiagnostics(r.PathValue("id"), r.Body); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeErr(w, httpError(http.StatusRequestEntityTooLarge, "bundle exceeds 1MB", err))
			return
		}
		writeErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]string{"status": "received"})
}

// nodeConfirmJoin flips the node record to joined for guest admissions.
func (a *api) nodeConfirmJoin(w http.ResponseWriter, r *http.Request) {
	node, err := a.nodeStore.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if node.Status != nodes.StatusApproved || node.Role != nodes.RoleGuest {
		writeErr(w, httpError(http.StatusConflict, "join confirm is for guest admissions", nil))
		return
	}
	if err := a.nodeStore.MarkJoined(node.ID); err != nil {
		writeErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, nodeStatusRole{
		ID: node.ID, Status: nodes.StatusJoined, Role: node.Role,
	})
}

// nodeResources stores an idempotent full-replace onboarding checklist.
func (a *api) nodeResources(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Resources []nodes.ResourceCheck `json:"resources"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, httpError(http.StatusBadRequest, "invalid body", err))
		return
	}
	node, err := a.nodeStore.ReplaceResources(r.PathValue("id"), req.Resources)
	if err != nil {
		writeErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, nodeResources{ID: node.ID, Resources: node.Resources})
}

// nodePullStatus records LAN registry pre-pull progress from the joining
// laptop (knowledge of the node id is the auth).
func (a *api) nodePullStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Event    string `json:"event"`
		Progress int    `json:"progress"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, httpError(http.StatusBadRequest, "invalid body", err))
		return
	}
	node, err := a.nodeStore.MarkPull(r.PathValue("id"), req.Event, req.Progress)
	if err != nil {
		writeErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, nodePullStatus{ID: node.ID, Pull: node.PullState})
}

// pullGate computes the pre-pull turn info for a node: a host may pull when
// a slot is free or when it is already pulling (idempotent re-polls);
// queue_position counts the active pullers.
func (a *api) pullGate(nodeID string) (bool, int) {
	pullers := a.nodeStore.FreshPullers()
	otherPullers := 0
	ownPull := false
	for _, id := range pullers {
		if id == nodeID {
			ownPull = true
		} else {
			otherPullers++
		}
	}
	canPull := ownPull || otherPullers < a.pullConcurrency
	queuePosition := 0
	if !canPull {
		queuePosition = len(pullers)
	}
	return canPull, queuePosition
}

// envPullConcurrency is how many hosts may pull the session image at once.
// Defaults to 2; invalid values fall back to the default and values below
// 1 are clamped to 1 so the queue can always make progress.
func envPullConcurrency() int {
	raw := os.Getenv("IMAGE_PULL_CONCURRENCY")
	if raw == "" {
		return 2
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 2
	}
	if n < 1 {
		return 1
	}
	return n
}

// rateLimiter is a tiny per-IP sliding-window limiter for the public
// register endpoint (LAN spam control, not DDoS protection).
type rateLimiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	limit  int
	window time.Duration
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{hits: make(map[string][]time.Time), limit: limit, window: window}
}

func (l *rateLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-l.window)
	kept := l.hits[ip][:0]
	for _, t := range l.hits[ip] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.hits[ip] = kept
		return false
	}
	l.hits[ip] = append(kept, now)
	return true
}
