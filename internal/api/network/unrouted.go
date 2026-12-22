package network

import (
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

// Unrouted answers requests that match no Networking path.
func Unrouted(
	tokenContext func(string) (appidentity.TokenContext, error),
	newRequestID func() string,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tokens := r.Header.Values("X-Auth-Token")
		if len(tokens) != 1 || tokens[0] == "" {
			writeUnauthorized(w)
			return
		}
		if _, err := tokenContext(tokens[0]); err != nil {
			writeUnauthorized(w)
			return
		}
		w.Header().Set("X-Openstack-Request-Id", newRequestID())
		writeError(w, http.StatusNotFound, "HTTPNotFound", "The resource could not be found.")
	}
}
