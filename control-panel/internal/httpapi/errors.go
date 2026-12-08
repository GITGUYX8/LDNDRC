package httpapi

import (
	"errors"
	"log"
	"net/http"

	"github.com/ldndrc/control-panel/internal/httpx"
	"github.com/ldndrc/control-panel/internal/nodes"
	"github.com/ldndrc/control-panel/internal/sessions"
)

// HTTPError attaches a wire status and a client-safe message to a wrapped
// error. Handlers wrap failures that need a status the sentinel table cannot
// infer (413 for an oversized bundle, 500 with a feature-specific message).
type HTTPError struct {
	Status int
	Public string
	Err    error
}

func (e *HTTPError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Public
}

func (e *HTTPError) Unwrap() error { return e.Err }

func httpError(status int, public string, err error) *HTTPError {
	return &HTTPError{Status: status, Public: public, Err: err}
}

var (
	errUnauthorized = httpError(http.StatusUnauthorized, "unauthorized", nil)
	errForbidden    = httpError(http.StatusForbidden, "forbidden", nil)
)

// errorBody is the single JSON error envelope.
type errorBody struct {
	Error string `json:"error"`
}

// writeErr is the one error responder. Explicit HTTPError values keep their
// status/message; otherwise the store sentinels map to statuses, and every
// unrecognised error becomes a sanitized 500 — raw Go error strings (path
// errors, os.Rename failures) never reach the wire.
func writeErr(w http.ResponseWriter, err error) {
	var he *HTTPError
	if errors.As(err, &he) {
		httpx.WriteJSON(w, he.Status, errorBody{he.Public})
		return
	}
	switch {
	case errors.Is(err, sessions.ErrNotFound), errors.Is(err, nodes.ErrNotFound):
		httpx.WriteJSON(w, http.StatusNotFound, errorBody{"not found"})
	case errors.Is(err, sessions.ErrForbidden):
		httpx.WriteJSON(w, http.StatusForbidden, errorBody{"forbidden"})
	case errors.Is(err, sessions.ErrSessionExists), errors.Is(err, nodes.ErrInvalidStatus):
		httpx.WriteJSON(w, http.StatusConflict, errorBody{"conflict"})
	case errors.Is(err, nodes.ErrInvalidInput), errors.Is(err, nodes.ErrInvalidPullEvent):
		httpx.WriteJSON(w, http.StatusBadRequest, errorBody{"invalid input"})
	default:
		log.Printf("http error: %v", err)
		httpx.WriteJSON(w, http.StatusInternalServerError, errorBody{"internal error"})
	}
}
