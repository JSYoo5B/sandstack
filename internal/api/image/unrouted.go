package image

import (
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

// Unrouted answers requests that match no Image path.
func Unrouted(
	tokenContext func(string) (appidentity.TokenContext, error),
	newRequestID func() string,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		tokens := r.Header.Values("X-Auth-Token")
		if len(tokens) != 1 || tokens[0] == "" {
			writeUnauthorized(w, r)
			return
		}
		if _, err := tokenContext(tokens[0]); err != nil {
			writeUnauthorized(w, r)
			return
		}
		w.Header().Set("X-Openstack-Request-Id", newRequestID())
		writeError(w, r, resourceNotFound, http.StatusNotFound)
	}
}
