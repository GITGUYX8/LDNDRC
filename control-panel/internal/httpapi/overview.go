package httpapi

import (
	"log"
	"net"
	"net/http"
	"strings"

	"github.com/ldndrc/control-panel/internal/httpx"
	"github.com/ldndrc/control-panel/internal/nodes"
	"github.com/ldndrc/control-panel/internal/sessions"
)

// overviewResponse is the student record page: one call that answers "who am
// I on this platform" — session history, pod shape, GPU shape, and the
// requester's role (Host laptop serving others vs guest).
type overviewResponse struct {
	Username string             `json:"username"`
	Sessions []sessions.Session `json:"sessions,omitempty"`
	Spec     *sessions.Spec     `json:"spec,omitempty"`
	Device   overviewDevice     `json:"device"`
}

type overviewDevice struct {
	Role       string      `json:"role"`
	Node       *nodes.Node `json:"node,omitempty"`
	PodsOnNode *podsOnNode `json:"podsOnNode,omitempty"`
}

type podsOnNode struct {
	Total   int      `json:"total"`
	Others  int      `json:"others"`
	Members []string `json:"members"`
}

func (a *api) overview(w http.ResponseWriter, r *http.Request) {
	claims, ok := bearerClaims(r, a.authSvc)
	if !ok {
		writeErr(w, errUnauthorized)
		return
	}
	user := claims.Username
	resp := overviewResponse{Username: user, Device: overviewDevice{Role: "guest"}}

	if a.history != nil {
		resp.Sessions = a.history.History(user)
	}
	if a.lens != nil {
		spec := a.lens.Spec()
		resp.Spec = &spec
	}

	nodeName := resolveNodeName(r, a.ips)
	if nodeName != "" {
		// A request originating from a node's LAN address means the
		// student is on that Host laptop, nodeStore or not.
		resp.Device.Role = "host"
		if a.nodeStore != nil {
			for _, n := range a.nodeStore.List() {
				if n.NodeName == nodeName && n.Status == nodes.StatusJoined {
					found := n
					resp.Device.Node = &found
					break
				}
			}
		}
	}
	if nodeName != "" && a.lens != nil {
		if podIDs, err := a.lens.SessionPodsOnNode(nodeName); err == nil {
			pods := &podsOnNode{Total: len(podIDs), Members: []string{}, Others: 0}
			if a.registry != nil {
				byID := map[string]string{}
				for _, s := range a.registry.AllSessions() {
					byID[s.ID] = s.Username
				}
				for _, id := range podIDs {
					owner := byID[id]
					if owner == "" {
						owner = "unknown"
					}
					pods.Members = append(pods.Members, owner)
					if owner != user {
						pods.Others++
					}
				}
			}
			resp.Device.PodsOnNode = pods
		}
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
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
