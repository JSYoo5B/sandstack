package identity

import (
	"errors"
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

type administrativeOperation struct {
	method string
	path   string
	action string
}

var administrativeOperations = []administrativeOperation{
	{method: http.MethodGet, path: "/roles", action: "identity:list_roles"},
	{method: http.MethodGet, path: "/role_inferences", action: "identity:list_role_inference_rules"},
	{method: http.MethodGet, path: "/role_assignments", action: "identity:list_role_assignments"},
	{method: http.MethodGet, path: "/domains", action: "identity:list_domains"},
	{method: http.MethodGet, path: "/projects", action: "identity:list_projects"},
	{method: http.MethodPost, path: "/projects", action: "identity:create_project"},
	{method: http.MethodGet, path: "/users", action: "identity:list_users"},
	{method: http.MethodGet, path: "/groups", action: "identity:list_groups"},
	{method: http.MethodGet, path: "/groups/{groupID}", action: "identity:get_group"},
	{method: http.MethodGet, path: "/services", action: "identity:list_services"},
	{method: http.MethodGet, path: "/services/{serviceID}", action: "identity:get_service"},
	{method: http.MethodGet, path: "/endpoints", action: "identity:list_endpoints"},
	{method: http.MethodGet, path: "/endpoints/{endpointID}", action: "identity:get_endpoint"},
	{method: http.MethodGet, path: "/policies", action: "identity:list_policies"},
}

func (h handler) refuseAdministration(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := h.requireToken(w, r)
		if !ok {
			return
		}
		h.writeReadError(w, r, h.service.AuthorizeAdministration(token), action, "Unable to authorize the request.")
	}
}

func (h handler) getRole(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	roleID := pathParam(r, "roleID")
	err := h.service.GetRole(token, roleID)
	if errors.Is(err, appidentity.ErrRoleNotFound) {
		h.writeError(w, r, http.StatusNotFound, "Could not find role: "+roleID+".")
		return
	}
	h.writeReadError(w, r, err, "identity:get_role", "Unable to get the role.")
}
