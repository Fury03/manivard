package api

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

// operator guards a route that records what an operator did on chain. With no token set
// it lets everything through, as before; with one, the caller must send
// "Authorization: Bearer <token>".
func (s *Server) operator(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.OperatorToken != "" {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.OperatorToken)) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="manivard operator"`)
				writeError(w, http.StatusUnauthorized, "this needs the operator token: send it as Authorization: Bearer <token>")
				return
			}
		}
		next(w, r)
	}
}
