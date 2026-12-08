package httpapi

import (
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

// OverviewDeps are the optional enrichments for GET /api/overview. A nil
// field turns that feature off; the composition root decides, so a missing
// dependency is a visible field, not silently-ignored variadic input.
type OverviewDeps struct {
	History  HistoryReader
	Lens     ClusterLens
	Registry SessionRegistry
	IPs      NodeIPResolver
}

// Deps are the resolved collaborators for the API. Auth and Authenticator are
// required; nil optional fields turn the corresponding route group off, and
// the composition root decides which features exist.
type Deps struct {
	Auth          *auth.Service
	Authenticator auth.Authenticator
	Sessions      sessionStore
	Nodes         *nodes.Store
	Minter        nodes.Minter
	Portal        *portal.Handler
	Overview      OverviewDeps
}
