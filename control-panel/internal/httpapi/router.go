// Package httpapi wires the HTTP routes for the control panel: health, login,
// sessions, the student overview, node onboarding, and the LAN portal.
package httpapi

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/ldndrc/control-panel/internal/auth"
	"github.com/ldndrc/control-panel/internal/httpx"
	"github.com/ldndrc/control-panel/internal/nodes"
	"github.com/ldndrc/control-panel/internal/portal"
	"github.com/ldndrc/control-panel/internal/sessions"
)

// api holds the resolved dependencies and onboarding configuration shared by
// every handler method.
type api struct {
	authSvc   *auth.Service
	authn     auth.Authenticator
	store     sessionStore
	nodeStore *nodes.Store
	minter    nodes.Minter
	portal    *portal.Handler

	history  HistoryReader
	lens     ClusterLens
	registry SessionRegistry
	ips      NodeIPResolver

	// Node-onboarding configuration, read once at construction.
	joinKey         string
	autoApprove     bool
	joinURL         string
	sessionImage    string
	registryURL     string
	pullConcurrency int
	limiter         *rateLimiter
}

// NewRouter builds the root handler from resolved dependencies.
func NewRouter(deps Deps) http.Handler {
	a := &api{
		authSvc:   deps.Auth,
		authn:     deps.Authenticator,
		store:     deps.Sessions,
		nodeStore: deps.Nodes,
		minter:    deps.Minter,
		portal:    deps.Portal,
		history:   deps.Overview.History,
		lens:      deps.Overview.Lens,
		registry:  deps.Overview.Registry,
		ips:       deps.Overview.IPs,
	}
	if deps.Nodes != nil {
		a.joinKey = os.Getenv("JOIN_KEY")
		a.autoApprove = os.Getenv("AUTO_APPROVE") == "true"
		a.joinURL = os.Getenv("K3S_JOIN_URL")
		a.sessionImage = os.Getenv("SESSION_IMAGE")
		if a.sessionImage == "" {
			a.sessionImage = sessions.DefaultSessionImage
		}
		a.registryURL = os.Getenv("IMAGE_REGISTRY_URL")
		a.pullConcurrency = envPullConcurrency()
		a.limiter = newRateLimiter(10, time.Minute)
	}
	mux := http.NewServeMux()
	a.routes(mux)
	return logRequests(guardCSRF(deps.Auth, mux))
}

// routes registers every wire path. Route groups appear only when their
// dependency is present.
func (a *api) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", a.health)
	mux.HandleFunc("POST /api/auth/login", a.login)
	if a.store != nil {
		a.sessionRoutes(mux)
	}
	mux.HandleFunc("GET /api/overview", a.overview)
	if a.nodeStore != nil {
		a.nodeRoutes(mux)
	}
	if a.portal != nil {
		a.portalRoutes(mux)
	}
	// Student SPA (embedded UI-1 bundle, placeholder until then): exact
	// dist files when present, index.html fallback for client routes.
	// Registered last; /api/*, /healthz, and /portal routes win by
	// specificity.
	mux.HandleFunc("GET /", SPAHandler().ServeHTTP)
}

// portalRoutes serves the LAN onboarding portal — reachable before device
// approval by design. All GET routes: they pass through guardCSRF untouched,
// and the count/stats endpoints are read-only.
func (a *api) portalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /portal", a.portal.Page)
	mux.HandleFunc("GET /portal/{$}", a.portal.Page)
	mux.HandleFunc("GET /portal/"+portal.ArtifactSh, a.portal.DownloadHandler(portal.ArtifactSh))
	mux.HandleFunc("GET /portal/"+portal.ArtifactPs1, a.portal.DownloadHandler(portal.ArtifactPs1))
	mux.HandleFunc("GET /api/downloads/count", a.portal.PublicCount)
	mux.HandleFunc("GET /api/downloads/stats", a.requireRole(auth.OperatorRole, a.portal.Stats))
}

func (a *api) health(w http.ResponseWriter, _ *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// requireRole wraps an admin handler: it authenticates the bearer token and,
// when successful, checks that the claims carry role. Student routes do not
// use it. Enforcement is real even though today's tokens are all operators.
func (a *api) requireRole(role string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := bearerClaims(r, a.authSvc)
		if !ok {
			writeErr(w, errUnauthorized)
			return
		}
		for _, got := range claims.Roles {
			if got == role {
				next(w, r)
				return
			}
		}
		writeErr(w, errForbidden)
	}
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s", r.Method, r.URL.Path)
		next.ServeHTTP(w, r)
	})
}
