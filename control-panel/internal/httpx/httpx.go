// Package httpx holds the small HTTP helpers shared by the panel's HTTP
// handlers (the API and the onboarding portal). It exists so the JSON
// response envelope and the client-address rule have exactly one definition.
package httpx

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
)

// WriteJSON writes body as a JSON response with the given status.
func WriteJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("write json: %v", err)
	}
}

// ClientIP is the plain remote address (no proxy headers — the only
// expected hop is the AP/gateway on the same L2 as the master).
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
