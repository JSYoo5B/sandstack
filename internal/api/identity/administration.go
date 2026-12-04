package identity

import (
	"errors"
	"net/http"
	"slices"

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
	{method: http.MethodGet, path: "/roles", action: "identity:list_roles"},
	{method: http.MethodGet, path: "/role_inferences", action: "identity:list_role_inference_rules"},
	{method: http.MethodGet, path: "/role_assignments", action: "identity:list_role_assignments"},
	{method: http.MethodGet, path: "/domains", action: "identity:list_domains"},
	{method: http.MethodGet, path: "/projects", action: "identity:list_projects", domainTarget: true},
	{method: http.MethodGet, path: "/users", action: "identity:list_users", domainTarget: true},
	{method: http.MethodGet, path: "/groups", action: "identity:list_groups"},
	{method: http.MethodGet, path: "/groups/{groupID}", action: "identity:get_group", member: lookupGroup},
	{method: http.MethodGet, path: "/services", action: "identity:list_services"},
	{method: http.MethodGet, path: "/services/{serviceID}", action: "identity:get_service", member: lookupService},
	{method: http.MethodGet, path: "/endpoints", action: "identity:list_endpoints"},
	{method: http.MethodGet, path: "/endpoints/{endpointID}", action: "identity:get_endpoint", member: lookupEndpoint},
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

func lookupGroup(h handler, r *http.Request) (string, bool) {
	groupID := pathParam(r, "groupID")
	_, found := h.service.LookupGroup(groupID)
	return "Could not find group: " + groupID + ".", found
}

func lookupService(h handler, r *http.Request) (string, bool) {
	serviceID := pathParam(r, "serviceID")
	found := slices.ContainsFunc(h.service.Catalog(), func(entry CatalogEntry) bool {
		return entry.ServiceID == serviceID
	})
	return "Could not find service: " + serviceID + ".", found
}

func lookupEndpoint(h handler, r *http.Request) (string, bool) {
	endpointID := pathParam(r, "endpointID")
	found := slices.ContainsFunc(h.service.Catalog(), func(entry CatalogEntry) bool {
		return entry.EndpointID == endpointID
	})
	return "Could not find endpoint: " + endpointID + ".", found
}

func (h handler) getRole(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	_, err := h.service.GetRole(token, pathParam(r, "roleID"))
	h.writeServiceError(w, r, err, "identity:get_role", "Unable to get the role.")
}
