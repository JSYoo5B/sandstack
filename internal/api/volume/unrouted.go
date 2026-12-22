package volume

import (
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// Unrouted answers requests that match no Block Storage route or method.
func Unrouted(
	tokenContext func(string) (appidentity.TokenContext, error),
	newRequestID func() string,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		requestID := newRequestID()
		w.Header().Set("X-Openstack-Request-Id", requestID)
		w.Header().Set("X-Compute-Request-Id", requestID)
		tokens := r.Header.Values("X-Auth-Token")
		if len(tokens) == 1 && tokens[0] != "" {
			if _, err := tokenContext(tokens[0]); err == nil {
				w.Header().Set("Cache-Control", "no-store")
				webob.Write(w, r, http.StatusNotFound, "The resource could not be found.", "")
				return
			}
		}
		writeUnauthorized(w)
	}
}
