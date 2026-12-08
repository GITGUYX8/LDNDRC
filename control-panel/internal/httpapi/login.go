package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/ldndrc/control-panel/internal/auth"
	"github.com/ldndrc/control-panel/internal/httpx"
)

// login verifies credentials through the auth seam and issues a session token.
func (a *api) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, httpError(http.StatusBadRequest, "invalid body", err))
		return
	}
	if req.Username == "" || req.Password == "" {
		writeErr(w, httpError(http.StatusUnauthorized, "username and password required", nil))
		return
	}
	if err := a.authn.Authenticate(req.Username, req.Password); err != nil {
		writeErr(w, httpError(http.StatusUnauthorized, "invalid credentials", err))
		return
	}
	token, err := a.authSvc.Issue(req.Username)
	if err != nil {
		writeErr(w, httpError(http.StatusInternalServerError, "token issue failed", err))
		return
	}
	a.authSvc.SetSessionCookie(w, token)
	httpx.WriteJSON(w, http.StatusOK, map[string]string{
		"token": token, "csrf_token": a.authSvc.IssueCSRF(token),
	})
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
