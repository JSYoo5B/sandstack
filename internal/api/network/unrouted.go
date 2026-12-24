package network

import (
	"net/http"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

// Unrouted answers requests that match no Networking path.
func Unrouted(
	tokenContext func(string) (appidentity.TokenContext, error),
	newRequestID func() string,
) http.HandlerFunc {
	return identified(tokenContext, newRequestID, func(w http.ResponseWriter, _ *http.Request) {
		writeResourceNotFound(w)
	})
}

// RefuseMethod answers a method that a served path does not accept. The
// extension documents alone answer as a missing resource, a create or delete
// from the extension router and any other method from pecan.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/resource.py#L47-L57
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/pecan_wsgi/controllers/extensions.py#L36-L43
func RefuseMethod(
	tokenContext func(string) (appidentity.TokenContext, error),
	newRequestID func() string,
) http.HandlerFunc {
	return identified(tokenContext, newRequestID, func(w http.ResponseWriter, r *http.Request) {
		if rest, found := strings.CutPrefix(r.URL.Path, Path+"/extensions"); found {
			alias := strings.Trim(rest, "/") != ""
			if !alias && r.Method == http.MethodPost || alias && r.Method == http.MethodDelete {
				writeExtensionNotFound(w, r, "Resource not found.")
				return
			}
			writeResourceNotFound(w)
			return
		}
		writeError(w, http.StatusMethodNotAllowed, "HTTPMethodNotAllowed",
			"The server could not comply with the request since it is either malformed or otherwise incorrect.")
	})
}

func identified(
	tokenContext func(string) (appidentity.TokenContext, error),
	newRequestID func() string,
	next http.HandlerFunc,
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
		next(w, r)
	}
}
