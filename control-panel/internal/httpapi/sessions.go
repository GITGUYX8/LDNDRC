package httpapi

import (
	"errors"
	"log"
	"net/http"

	"github.com/ldndrc/control-panel/internal/httpx"
	"github.com/ldndrc/control-panel/internal/sessions"
)

// sessionEnvelope keeps the session wire shape in one place.
type sessionEnvelope struct {
	Session sessions.Session `json:"session"`
}

type sessionsEnvelope struct {
	Sessions []sessions.Session `json:"sessions"`
}

func (a *api) sessionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/sessions", a.createSession)
	mux.HandleFunc("GET /api/sessions", a.listSessions)
	mux.HandleFunc("GET /api/sessions/{id}", a.getSession)
	mux.HandleFunc("DELETE /api/sessions/{id}", a.deleteSession)
}

func (a *api) createSession(w http.ResponseWriter, r *http.Request) {
	claims, ok := bearerClaims(r, a.authSvc)
	if !ok {
		writeErr(w, errUnauthorized)
		return
	}
	session, err := a.store.Create(claims.Username)
	if err != nil {
		if errors.Is(err, sessions.ErrSessionExists) {
			writeErr(w, err)
			return
		}
		log.Printf("provision failed for %s: %v", claims.Username, err)
		writeErr(w, httpError(http.StatusInternalServerError, "provision failed", err))
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, sessionEnvelope{session})
}

func (a *api) listSessions(w http.ResponseWriter, r *http.Request) {
	claims, ok := bearerClaims(r, a.authSvc)
	if !ok {
		writeErr(w, errUnauthorized)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sessionsEnvelope{a.store.List(claims.Username)})
}

func (a *api) getSession(w http.ResponseWriter, r *http.Request) {
	claims, ok := bearerClaims(r, a.authSvc)
	if !ok {
		writeErr(w, errUnauthorized)
		return
	}
	session, err := a.store.Get(claims.Username, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sessionEnvelope{session})
}

func (a *api) deleteSession(w http.ResponseWriter, r *http.Request) {
	claims, ok := bearerClaims(r, a.authSvc)
	if !ok {
		writeErr(w, errUnauthorized)
		return
	}
	session, err := a.store.Delete(claims.Username, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sessionEnvelope{session})
}
