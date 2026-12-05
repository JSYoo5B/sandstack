package identity

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

type placeholder struct {
	method       string
	path         string
	action       string
	domainTarget bool
	member       func(h handler, r *http.Request) (string, bool)
}

var placeholders = []placeholder{
	{method: http.MethodGet, path: "/policies", action: "identity:list_policies"},
}

func registerPlaceholders(router chi.Router, h handler) {
	for _, route := range placeholders {
		router.Method(route.method, identityPath+route.path, h.placeholder(route))
		if route.method == http.MethodGet {
			router.Method(http.MethodHead, identityPath+route.path, h.placeholder(route))
		}
	}
}

func (h handler) placeholder(route placeholder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := h.requireToken(w, r)
		if !ok {
			return
		}
		err := h.service.AuthorizePlaceholder(token, appidentity.PolicyRequest{
			Action:       route.action,
			DomainTarget: route.domainTarget,
		})
		if errors.Is(err, appidentity.ErrNotImplemented) && route.member != nil {
			if message, found := route.member(h, r); !found {
				h.writeError(w, r, http.StatusNotFound, message)
				return
			}
		}
		h.writeServiceError(w, r, err, route.action, "Unable to authorize the request.")
	}
}
