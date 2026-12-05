package identity

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

type grantRoute struct {
	scope     string
	actor     string
	system    bool
	inherited bool
}

func registerGrants(router chi.Router, h handler) {
	for _, route := range []grantRoute{
		{scope: "/projects/{projectID}", actor: "/users/{userID}"},
		{scope: "/projects/{projectID}", actor: "/groups/{groupID}"},
		{scope: "/domains/{domainID}", actor: "/users/{userID}"},
		{scope: "/domains/{domainID}", actor: "/groups/{groupID}"},
		{scope: "/system", actor: "/users/{userID}", system: true},
		{scope: "/system", actor: "/groups/{groupID}", system: true},
	} {
		listPath := identityPath + route.scope + route.actor + "/roles"
		getAndHead(router, listPath, h.listGrants(route))
		h.registerGrantMember(router, listPath+"/{roleID}", route)
	}
	inheritPath := identityPath + "/OS-INHERIT"
	for _, route := range []grantRoute{
		{scope: "/domains/{domainID}", actor: "/users/{userID}", inherited: true},
		{scope: "/domains/{domainID}", actor: "/groups/{groupID}", inherited: true},
		{scope: "/projects/{projectID}", actor: "/users/{userID}", inherited: true},
		{scope: "/projects/{projectID}", actor: "/groups/{groupID}", inherited: true},
	} {
		rolesPath := inheritPath + route.scope + route.actor + "/roles"
		if route.scope == "/domains/{domainID}" {
			getAndHead(router, rolesPath+"/inherited_to_projects", h.listGrants(route))
		}
		h.registerGrantMember(router, rolesPath+"/{roleID}/inherited_to_projects", route)
	}
}

func (h handler) registerGrantMember(router chi.Router, path string, route grantRoute) {
	getAndHead(router, path, h.changeGrant(route, appidentity.GrantCheck))
	router.Put(path, h.changeGrant(route, appidentity.GrantCreate))
	router.Delete(path, h.changeGrant(route, appidentity.GrantRevoke))
}

func grantFromRequest(r *http.Request, route grantRoute) appidentity.Grant {
	return appidentity.Grant{
		RoleID:    pathParam(r, "roleID"),
		UserID:    pathParam(r, "userID"),
		GroupID:   pathParam(r, "groupID"),
		ProjectID: pathParam(r, "projectID"),
		DomainID:  pathParam(r, "domainID"),
		System:    route.system,
		Inherited: route.inherited,
	}
}

func (h handler) listGrants(route grantRoute) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		grant := grantFromRequest(r, route)
		roles, err := h.service.ListGrants(authToken(r), grant)
		if err != nil {
			h.writeServiceError(w, r, err, grant.PolicyAction(appidentity.GrantList), "Unable to list the grants.")
			return
		}
		bodies := make([]map[string]any, 0, len(roles))
		for _, role := range roles {
			bodies = append(bodies, h.roleBody(r, role))
		}
		writeJSON(w, r, http.StatusOK, struct {
			Roles []map[string]any `json:"roles"`
			Links projectListLinks `json:"links"`
		}{Roles: bodies, Links: projectListLinks{Self: h.requestURL(r)}})
	}
}

func (h handler) changeGrant(route grantRoute, operation appidentity.GrantOperation) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		grant := grantFromRequest(r, route)
		var err error
		switch operation {
		case appidentity.GrantCheck:
			err = h.service.CheckGrant(authToken(r), grant)
		case appidentity.GrantCreate:
			err = h.service.CreateGrant(authToken(r), grant)
		default:
			err = h.service.RevokeGrant(authToken(r), grant)
		}
		if err != nil {
			h.writeServiceError(w, r, err, grant.PolicyAction(operation), "Unable to change the grant.")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
