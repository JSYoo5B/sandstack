package image

import (
	"net/http"
	"slices"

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
		w.Header().Set("X-Openstack-Request-Id", responseRequestID(r, newRequestID))
		writeUnmatched(w, r)
	}
}

var implementedMethods = []string{
	http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch,
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/common/wsgi.py#L204-L221
func writeUnmatched(w http.ResponseWriter, r *http.Request) {
	if slices.Contains(implementedMethods, r.Method) {
		writeError(w, r, resourceNotFound, http.StatusNotFound)
		return
	}
	writeError(w, r, methodNotImplemented, http.StatusNotImplemented)
}
