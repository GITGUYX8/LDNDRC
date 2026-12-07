// Package httpapi wires the HTTP routes for the control panel: health, login,
// and (when the client-go session store is wired) the session CRUD API.
package httpapi

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ldndrc/control-panel/internal/auth"
	"github.com/ldndrc/control-panel/internal/nodes"
	"github.com/ldndrc/control-panel/internal/portal"
	"github.com/ldndrc/control-panel/internal/sessions"
)

// sessionStore is the seam for the Kubernetes-backed session manager.
// The client-go implementation lives in internal/sessions and is wired in
// once the cluster manifests are finalised.
type sessionStore interface {
	Create(username string) (sessions.Session, error)
	List(username string) []sessions.Session
	Get(username, id string) (sessions.Session, error)
	Delete(username, id string) (sessions.Session, error)
}

// HistoryReader exposes full per-user session history (active + archived).
// Satisfied by *sessions.Store in production.
type HistoryReader interface {
	History(username string) []sessions.Session
}

// SessionRegistry maps pod session IDs back to owners.
// Satisfied by *sessions.Store in production.
type SessionRegistry interface {
	AllSessions() []sessions.Session
}

// ClusterLens reads cluster-level facts for the student record page.
// Satisfied by *sessions.KubernetesProvisioner in production.
type ClusterLens interface {
	Spec() sessions.Spec
	SessionPodsOnNode(nodeName string) ([]string, error)
}

// NodeIPResolver maps node names to LAN addresses for host detection.
// Satisfied by *nodes.IPIndex in production.
type NodeIPResolver interface {
	IPs() map[string]string
}

// resolveNodeName finds which cluster node (if any) the request came from.
// Behind Traefik the direct peer is the ingress, so X-Forwarded-For wins;
// the header is only trusted on the trusted LAN surface this panel serves.
func resolveNodeName(r *http.Request, ips NodeIPResolver) string {
	if ips == nil {
		return ""
	}
	byIP := ips.IPs()
	if len(byIP) == 0 {
		return ""
	}
	candidates := []string{}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		for _, part := range strings.Split(xff, ",") {
			candidates = append(candidates, strings.TrimSpace(part))
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	candidates = append(candidates, host)
	for _, ip := range candidates {
		if name, ok := byIP[ip]; ok {
			return name
		}
	}
	log.Printf("overview: no node match (candidates=%v, known=%v)", candidates, byIP)
	return ""
}

// NewRouter builds the root handler. authSvc provides JWT issuing/verifying;
// store, when non-nil, enables the session endpoints; nodeStore, when
// non-nil, enables the Host-onboarding node endpoints (minter may be nil
// outside the cluster, in which case approved polls report unavailable).
func NewRouter(authSvc *auth.Service, store ...sessionStore) http.Handler {
	return NewRouterWithNodes(authSvc, firstStore(store), nil, nil, nil)
}

func firstStore(store []sessionStore) sessionStore {
	if len(store) > 0 {
		return store[0]
	}
	return nil
}

// NewRouterWithNodes wires sessions, the nodes onboarding API, and the
// LAN onboarding portal. portalH, when non-nil, serves the pre-approval
// captive portal and download-counter routes (no auth — untrusted
// laptops must reach them).
//
// Extras extend the API without widening the core constructor. The
// student record page (GET /api/overview) enriches its answer from
// whichever of these are present:
//   - HistoryReader     — full per-user session history (the store)
//   - ClusterLens       — pod spec + pods per node (the provisioner)
//   - SessionRegistry   — owner attribution for pods (the store)
//   - NodeIPResolver    — node name -> LAN IP for host detection
//
// Unknown extras are ignored, so tests keep the short signatures.
func NewRouterWithNodes(authSvc *auth.Service, store sessionStore, nodeStore *nodes.Store, minter nodes.Minter, portalH *portal.Handler, extras ...any) http.Handler {
	var (
		history  HistoryReader
		lens     ClusterLens
		registry SessionRegistry
		ips      NodeIPResolver
	)
	for _, extra := range extras {
		// Sequential ifs, not a type switch: the production store satisfies
		// several of these at once, and a switch would bind only the first.
		if h, ok := extra.(HistoryReader); ok {
			history = h
		}
		if l, ok := extra.(ClusterLens); ok {
			lens = l
		}
		if reg, ok := extra.(SessionRegistry); ok {
			registry = reg
		}
		if res, ok := extra.(NodeIPResolver); ok {
			ips = res
		}
	}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", healthHandler)

	mux.HandleFunc("POST /api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
			return
		}
		// TODO(auth): replace with a real credential check (htpasswd, OIDC,
		// or a small user table). For now any non-empty password logs in.
		if req.Username == "" || req.Password == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "username and password required"})
			return
		}
		token, err := authSvc.Issue(req.Username)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "token issue failed"})
			return
		}
		authSvc.SetSessionCookie(w, token)
		writeJSON(w, http.StatusOK, map[string]string{"token": token, "csrf_token": authSvc.IssueCSRF(token)})
	})

	if store != nil {
		mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, r *http.Request) {
			claims, ok := bearerClaims(r, authSvc)
			if !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			session, err := store.Create(claims.Username)
			if err != nil {
				if err == sessions.ErrSessionExists {
					writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
					return
				}
				log.Printf("provision failed for %s: %v", claims.Username, err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "provision failed"})
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"session": session})
		})

		mux.HandleFunc("GET /api/sessions", func(w http.ResponseWriter, r *http.Request) {
			claims, ok := bearerClaims(r, authSvc)
			if !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"sessions": store.List(claims.Username)})
		})

		mux.HandleFunc("GET /api/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
			claims, ok := bearerClaims(r, authSvc)
			if !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			session, err := store.Get(claims.Username, r.PathValue("id"))
			if err != nil {
				writeSessionError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"session": session})
		})

		mux.HandleFunc("DELETE /api/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
			claims, ok := bearerClaims(r, authSvc)
			if !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			session, err := store.Delete(claims.Username, r.PathValue("id"))
			if err != nil {
				writeSessionError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"session": session})
		})
	}

	// Student record page: one call that answers "who am I on this
	// platform" — full session history, the pod shape, GPU shape, and the
	// requester's role (Host laptop serving others vs guest).
	mux.HandleFunc("GET /api/overview", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := bearerClaims(r, authSvc)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		user := claims.Username
		resp := map[string]any{"username": user}

		if history != nil {
			resp["sessions"] = history.History(user)
		}
		if lens != nil {
			resp["spec"] = lens.Spec()
		}

		device := map[string]any{"role": "guest"}
		nodeName := resolveNodeName(r, ips)
		if nodeName != "" {
			// A request originating from a node's LAN address means the
			// student is on that Host laptop, nodeStore or not.
			device["role"] = "host"
			if nodeStore != nil {
				for _, n := range nodeStore.List() {
					if n.NodeName == nodeName && n.Status == nodes.StatusJoined {
						device["node"] = n
						break
					}
				}
			}
		}
		if nodeName != "" && lens != nil {
			if podIDs, err := lens.SessionPodsOnNode(nodeName); err == nil {
				members := make([]string, 0, len(podIDs))
				others := make([]string, 0, len(podIDs))
				if registry != nil {
					byID := map[string]string{}
					for _, s := range registry.AllSessions() {
						byID[s.ID] = s.Username
					}
					for _, id := range podIDs {
						owner := byID[id]
						if owner == "" {
							owner = "unknown"
						}
						members = append(members, owner)
						if owner != user {
							others = append(others, owner)
						}
					}
				}
				device["podsOnNode"] = map[string]any{
					"total":   len(podIDs),
					"others":  len(others),
					"members": members,
				}
			}
		}
		resp["device"] = device
		// seenIP: which address the panel believed the request came from.
		// Diagnoses role-detection misses (proxy hops stripping XFF).
		if ips != nil {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				host = r.RemoteAddr
			}
			xff := r.Header.Get("X-Forwarded-For")
			device["seenIP"] = map[string]string{"xff": xff, "remote": host}
		}
		writeJSON(w, http.StatusOK, resp)
	})

	if nodeStore != nil {
		limiter := newRateLimiter(10, time.Minute)
		joinKey := os.Getenv("JOIN_KEY")
		autoApprove := os.Getenv("AUTO_APPROVE") == "true"
		joinURL := os.Getenv("K3S_JOIN_URL")
		sessionImage := os.Getenv("SESSION_IMAGE")
		if sessionImage == "" {
			sessionImage = sessions.DefaultSessionImage
		}
		registryURL := os.Getenv("IMAGE_REGISTRY_URL")
		pullConcurrency := envPullConcurrency()

		mux.HandleFunc("POST /api/nodes/register", func(w http.ResponseWriter, r *http.Request) {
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
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
				return
			}
			if joinKey != "" && req.JoinKey != joinKey {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "invalid join key"})
				return
			}
			if !limiter.allow(clientIP(r)) {
				writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit exceeded"})
				return
			}
			node, created, err := nodeStore.Register(req.Hostname, req.OS, req.Arch, req.CPU, req.RAMGB, req.GPU)
			if err != nil {
				if err == nodes.ErrInvalidInput {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				log.Printf("node register failed: %v", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "registration failed"})
				return
			}
			if created && autoApprove {
				node, err = nodeStore.Approve(node.ID)
				if err != nil {
					log.Printf("node auto-approve failed: %v", err)
				}
			}
			status := http.StatusCreated
			if !created {
				status = http.StatusOK
			}
			writeJSON(w, status, map[string]any{"id": node.ID, "status": node.Status})
		})

		mux.HandleFunc("GET /api/nodes/{id}", func(w http.ResponseWriter, r *http.Request) {
			node, err := nodeStore.Get(r.PathValue("id"))
			if err != nil {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown node id"})
				return
			}
			if changed, err := nodeStore.ExpireIfElapsed(node.ID, time.Now()); err == nil && changed {
				node.Status = nodes.StatusExpired
			}
			switch node.Status {
			case nodes.StatusApproved:
				// Guest-admitted machines join browser-only: they never
				// receive k3s credentials and do not pull the session
				// image, so the poll answers with the role only.
				if node.Role == nodes.RoleGuest {
					writeJSON(w, http.StatusOK, map[string]any{
						"status": node.Status, "role": node.Role,
						"node_name": node.NodeName,
					})
					return
				}
				if minter == nil {
					writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "join service unavailable"})
					return
				}
				if joinURL == "" {
					writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "join URL not configured"})
					return
				}
				// LAN registry pre-pull turn info. A host may pull when a
				// slot is free or when it is already pulling (idempotent
				// re-polls); queue_position counts the active pullers.
				canPull, queuePosition := pullGate(node.ID, nodeStore, pullConcurrency)
				pullFields := map[string]any{
					"image":          sessionImage,
					"registry":       registryURL,
					"can_pull":       canPull,
					"queue_position": queuePosition,
				}
				// Serve the stored token while it is fresh; mint a new one
				// otherwise. Re-polls after the minting response was missed
				// (script re-run, killed terminal, rate-limited poll) must
				// still yield join credentials — a fresh random token is
				// created only when the stored one is gone or past its TTL.
				token := node.Token
				if node.TokenID == "" || token == "" || node.MintedAt.IsZero() ||
					time.Now().After(node.MintedAt.Add(nodes.TokenTTL)) {
					minted, tokenID, err := minter.MintToken(r.Context(), node.NodeName, "ldndrc-"+node.ID)
					if err != nil {
						log.Printf("token mint failed for %s: %v", node.NodeName, err)
						writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "token mint failed"})
						return
					}
					if err := nodeStore.MarkMinted(node.ID, tokenID, minted); err != nil {
						log.Printf("mark minted failed for %s: %v", node.ID, err)
					}
					token = minted
				}
				resp := map[string]any{
					"status": node.Status, "k3s_url": joinURL,
					"k3s_token": token, "node_name": node.NodeName,
					"role": node.Role,
				}
				for k, v := range pullFields {
					resp[k] = v
				}
				writeJSON(w, http.StatusOK, resp)
			default:
				resp := map[string]any{"status": node.Status, "reason": node.Reason, "role": node.Role}
				// Joined nodes re-running the join script still need the
				// pre-pull fields (image/registry/can_pull) — the image
				// may be missing after a failed pull, and the retry path
				// goes through this response.
				if node.Status == nodes.StatusJoined {
					canPull, queuePosition := pullGate(node.ID, nodeStore, pullConcurrency)
					resp["image"] = sessionImage
					resp["registry"] = registryURL
					resp["can_pull"] = canPull
					resp["queue_position"] = queuePosition
				}
				writeJSON(w, http.StatusOK, resp)
			}
		})

		mux.HandleFunc("GET /api/nodes", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := bearerClaims(r, authSvc); !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"nodes": nodeStore.List()})
		})

		mux.HandleFunc("POST /api/nodes/{id}/approve", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := bearerClaims(r, authSvc); !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			node, err := nodeStore.Approve(r.PathValue("id"))
			if err != nil {
				writeNodeError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": node.ID, "status": node.Status})
		})

		mux.HandleFunc("POST /api/nodes/{id}/reject", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := bearerClaims(r, authSvc); !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			node, err := nodeStore.Reject(r.PathValue("id"))
			if err != nil {
				writeNodeError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": node.ID, "status": node.Status, "role": node.Role})
		})

		mux.HandleFunc("POST /api/nodes/{id}/deny", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := bearerClaims(r, authSvc); !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			var req struct {
				Reason string `json:"reason"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			node, err := nodeStore.Deny(r.PathValue("id"), req.Reason)
			if err != nil {
				writeNodeError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": node.ID, "status": node.Status})
		})

		// Diagnostics upload from the joining laptop. Auth is knowledge of
		// the node id (same model as the poll endpoint): bundles carry no
		// secrets by construction, and the id is unguessable enough for LAN.
		mux.HandleFunc("POST /api/nodes/{id}/diagnostics", func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, nodes.MaxDiagnosticsBytes)
			if err := nodeStore.SaveDiagnostics(r.PathValue("id"), r.Body); err != nil {
				if err == nodes.ErrNotFound {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
					return
				}
				if strings.Contains(err.Error(), "request body too large") {
					writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "bundle exceeds 1MB"})
					return
				}
				log.Printf("diagnostics save failed: %v", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "save failed"})
				return
			}
			writeJSON(w, http.StatusCreated, map[string]string{"status": "received"})
		})

		// ConfirmJoin flips the node record to joined for guest admissions.
		mux.HandleFunc("POST /api/nodes/{id}/confirm-join", func(w http.ResponseWriter, r *http.Request) {
			node, err := nodeStore.Get(r.PathValue("id"))
			if err != nil {
				writeNodeError(w, err)
				return
			}
			if node.Status != nodes.StatusApproved || node.Role != nodes.RoleGuest {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "join confirm is for guest admissions"})
				return
			}
			if err := nodeStore.MarkJoined(node.ID); err != nil {
				writeNodeError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": node.ID, "status": nodes.StatusJoined, "role": node.Role})
		})

		// Resource-checklist snapshot from the joining laptop: what was
		// already present vs what is installing/done/failed right now.
		// Idempotent full-replace; auth is knowledge of the node id.
		mux.HandleFunc("POST /api/nodes/{id}/resources", func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Resources []nodes.ResourceCheck `json:"resources"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
				return
			}
			node, err := nodeStore.ReplaceResources(r.PathValue("id"), req.Resources)
			if err != nil {
				if err == nodes.ErrNotFound {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
					return
				}
				if errors.Is(err, nodes.ErrInvalidInput) {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				log.Printf("resource save failed: %v", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "save failed"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": node.ID, "resources": node.Resources})
		})

		// LAN registry pre-pull progress from the joining laptop. Auth is
		// knowledge of the node id (same model as the poll + diagnostics
		// endpoints); no JWT, since the host has not joined the cluster yet.
		mux.HandleFunc("POST /api/nodes/{id}/pull-status", func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Event    string `json:"event"`
				Progress int    `json:"progress"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
				return
			}
			node, err := nodeStore.MarkPull(r.PathValue("id"), req.Event, req.Progress)
			if err != nil {
				if err == nodes.ErrNotFound {
					writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
					return
				}
				if err == nodes.ErrInvalidPullEvent {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
					return
				}
				log.Printf("pull status save failed: %v", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "save failed"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": node.ID, "pull": string(node.PullState)})
		})
	}

	if portalH != nil {
		// LAN onboarding portal — reachable before device approval by
		// design. All GET routes: they pass through guardCSRF untouched,
		// and the count/stats endpoints are read-only.
		mux.HandleFunc("GET /portal", portalH.Page)
		mux.HandleFunc("GET /portal/{$}", portalH.Page)
		mux.HandleFunc("GET /portal/"+portal.ArtifactSh, portalH.DownloadHandler(portal.ArtifactSh))
		mux.HandleFunc("GET /portal/"+portal.ArtifactPs1, portalH.DownloadHandler(portal.ArtifactPs1))
		mux.HandleFunc("GET /api/downloads/count", portalH.PublicCount)
		mux.HandleFunc("GET /api/downloads/stats", func(w http.ResponseWriter, r *http.Request) {
			if _, ok := bearerClaims(r, authSvc); !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			portalH.Stats(w, r)
		})
	}

	// Student SPA (embedded UI-1 bundle, placeholder until then): exact
	// dist files when present, index.html fallback for client routes.
	// Registered last; /api/*, /healthz, and /portal routes win by
	// specificity.
	mux.HandleFunc("GET /", SPAHandler().ServeHTTP)

	return logRequests(guardCSRF(authSvc, mux))
}

// pullGate computes the pre-pull turn info for a node: a host may pull when
// a slot is free or when it is already pulling (idempotent re-polls);
// queue_position counts the active pullers.
func pullGate(nodeID string, nodeStore *nodes.Store, pullConcurrency int) (bool, int) {
	pullers := nodeStore.FreshPullers()
	otherPullers := 0
	ownPull := false
	for _, id := range pullers {
		if id == nodeID {
			ownPull = true
		} else {
			otherPullers++
		}
	}
	canPull := ownPull || otherPullers < pullConcurrency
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

func writeNodeError(w http.ResponseWriter, err error) {
	if err == nodes.ErrNotFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	} else {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	}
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

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeSessionError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if err == sessions.ErrNotFound {
		status = http.StatusNotFound
	} else if err == sessions.ErrForbidden {
		status = http.StatusForbidden
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func healthHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// bearerClaims extracts and verifies the Authorization: Bearer token.
func bearerClaims(r *http.Request, authSvc *auth.Service) (*auth.Claims, bool) {
	h := r.Header.Get("Authorization")
	token, ok := strings.CutPrefix(h, "Bearer ")
	if !ok || token == "" {
		return nil, false
	}
	claims, err := authSvc.Verify(token)
	if err != nil {
		return nil, false
	}
	return claims, true
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("write json: %v", err)
	}
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s", r.Method, r.URL.Path)
		next.ServeHTTP(w, r)
	})
}
