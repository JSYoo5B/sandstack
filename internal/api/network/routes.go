package network

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

const (
	// CatalogPath is the base URL to which Gophercloud adds its API version.
	CatalogPath = "/network"
	// Path is the base path of the Networking v2.0 routes.
	Path = CatalogPath + "/v2.0"
)

type handler struct {
	service         *app.Service
	projectForToken func(string) (string, error)
	tokenContext    func(string) (appidentity.TokenContext, error)
	endpointURL     func(*http.Request, string) string
	newRequestID    func() string
}

type projectHandler func(http.ResponseWriter, *http.Request, string)

// Register installs the supported Networking operations on the root router.
func Register(
	router chi.Router,
	service *app.Service,
	projectForToken func(string) (string, error),
	tokenContext func(string) (appidentity.TokenContext, error),
	endpointURL func(*http.Request, string) string,
	newRequestID func() string,
) {
	h := handler{
		service: service, projectForToken: projectForToken, tokenContext: tokenContext,
		endpointURL: endpointURL, newRequestID: newRequestID,
	}
	router.Get(CatalogPath, h.listVersions)
	router.Get(CatalogPath+"/", h.listVersions)
	router.Get(Path+"/security-groups", h.withProject(h.listSecurityGroups))
	router.Post(Path+"/security-groups", h.withProject(withEmptyQuery(h.createSecurityGroup)))
	router.Get(Path+"/security-groups/{groupID}", h.withProject(withFieldsQuery(h.showSecurityGroup)))
	router.Put(Path+"/security-groups/{groupID}", h.withProject(withEmptyQuery(h.updateSecurityGroup)))
	router.Delete(Path+"/security-groups/{groupID}", h.withProject(withEmptyQuery(h.deleteSecurityGroup)))
	router.Get(Path+"/security-group-rules", h.withProject(h.listSecurityGroupRules))
	router.Post(Path+"/security-group-rules", h.withProject(withEmptyQuery(h.createSecurityGroupRule)))
	router.Get(Path+"/security-group-rules/{ruleID}", h.withProject(withFieldsQuery(h.showSecurityGroupRule)))
	router.Delete(Path+"/security-group-rules/{ruleID}", h.withProject(withEmptyQuery(h.deleteSecurityGroupRule)))
	router.Get(Path+"/networks", h.withIdentity(h.listNetworks))
	router.Post(Path+"/networks", h.withProject(withEmptyQuery(h.createNetwork)))
	router.Get(Path+"/networks/{networkID}", h.withIdentity(withFieldsQuery(h.showNetwork)))
	router.Put(Path+"/networks/{networkID}", h.withProject(withEmptyQuery(h.updateNetwork)))
	router.Delete(Path+"/networks/{networkID}", h.withProject(withEmptyQuery(h.deleteNetwork)))
	router.Get(Path+"/subnets", h.withIdentity(h.listSubnets))
	router.Post(Path+"/subnets", h.withProject(withEmptyQuery(h.createSubnet)))
	router.Get(Path+"/subnets/{subnetID}", h.withIdentity(withFieldsQuery(h.showSubnet)))
	router.Put(Path+"/subnets/{subnetID}", h.withProject(withEmptyQuery(h.updateSubnet)))
	router.Delete(Path+"/subnets/{subnetID}", h.withProject(withEmptyQuery(h.deleteSubnet)))
	router.Get(Path+"/ports", h.withProject(h.listPorts))
	router.Post(Path+"/ports", h.withProject(withEmptyQuery(h.createPort)))
	router.Get(Path+"/ports/{portID}", h.withProject(withFieldsQuery(h.showPort)))
	router.Put(Path+"/ports/{portID}", h.withProject(withEmptyQuery(h.updatePort)))
	router.Delete(Path+"/ports/{portID}", h.withProject(withEmptyQuery(h.deletePort)))
	router.Get(Path+"/routers", h.withProject(h.listRouters))
	router.Post(Path+"/routers", h.withProject(withEmptyQuery(h.createRouter)))
	router.Get(Path+"/routers/{routerID}", h.withProject(withFieldsQuery(h.showRouter)))
	router.Put(Path+"/routers/{routerID}", h.withProject(withEmptyQuery(h.updateRouter)))
	router.Delete(Path+"/routers/{routerID}", h.withProject(withEmptyQuery(h.deleteRouter)))
	router.Get(Path+"/floatingips", h.withProject(h.listFloatingIPs))
	router.Post(Path+"/floatingips", h.withProject(withEmptyQuery(h.createFloatingIP)))
	router.Get(Path+"/floatingips/{floatingIPID}", h.withProject(withFieldsQuery(h.showFloatingIP)))
	router.Put(Path+"/floatingips/{floatingIPID}", h.withProject(withEmptyQuery(h.updateFloatingIP)))
	router.Delete(Path+"/floatingips/{floatingIPID}", h.withProject(withEmptyQuery(h.deleteFloatingIP)))
	router.Put(Path+"/routers/{routerID}/add_router_interface",
		h.withProject(withEmptyQuery(h.changeRouterInterface(addRouterInterface))))
	router.Put(Path+"/routers/{routerID}/remove_router_interface",
		h.withProject(withEmptyQuery(h.changeRouterInterface(removeRouterInterface))))
	router.Put(Path+"/routers/{routerID}/add_extraroutes",
		h.withProject(withEmptyQuery(h.changeRouterRoutes("add_extraroutes", h.service.AddRouterRoutes))))
	router.Put(Path+"/routers/{routerID}/remove_extraroutes",
		h.withProject(withEmptyQuery(h.changeRouterRoutes("remove_extraroutes", h.service.RemoveRouterRoutes))))
	h.registerTags(router)
	router.Get(Path+"/availability_zones", h.withProject(h.listAvailabilityZones))
	h.registerQuotas(router)
	h.registerRBACPolicies(router)
	h.registerSubnetPools(router)
	h.registerAddressScopes(router)
	h.registerExtensions(router)
}

func (h handler) withProject(next projectHandler) http.HandlerFunc {
	return h.withIdentity(func(w http.ResponseWriter, r *http.Request, projectID string) {
		if projectID == "" {
			writeError(w, http.StatusForbidden, "PolicyNotAuthorized", "A project-scoped token is required.")
			return
		}
		next(w, r, projectID)
	})
}

func (h handler) withIdentity(next projectHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tokens := r.Header.Values("X-Auth-Token")
		if len(tokens) != 1 || tokens[0] == "" {
			writeUnauthorized(w)
			return
		}
		projectID, err := h.projectForToken(tokens[0])
		if errors.Is(err, appidentity.ErrProjectScopeRequired) {
			projectID = ""
		} else if err != nil || projectID == "" {
			writeUnauthorized(w)
			return
		}
		w.Header().Set("X-Openstack-Request-Id", h.newRequestID())
		next(w, r, projectID)
	}
}

func withEmptyQuery(next projectHandler) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if r.URL.RawQuery != "" {
			writeError(w, http.StatusBadRequest, "BadRequest", "This operation requires an empty query string.")
			return
		}
		next(w, r, projectID)
	}
}

func withFieldsQuery(next projectHandler) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeError(w, http.StatusBadRequest, "BadRequest", "This operation requires an empty query string.")
			return
		}
		for key := range query {
			if key != "fields" {
				writeError(w, http.StatusBadRequest, "BadRequest", "This operation requires an empty query string.")
				return
			}
		}
		next(w, r, projectID)
	}
}

type neutronError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Detail  string `json:"detail"`
}

type authError struct {
	Code    int    `json:"code"`
	Title   string `json:"title"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, status int, kind, message string) {
	writeJSON(w, status, struct {
		Error neutronError `json:"NeutronError"`
	}{Error: neutronError{Type: kind, Message: message}})
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Keystone")
	writeJSON(w, http.StatusUnauthorized, struct {
		Error authError `json:"error"`
	}{Error: authError{
		Code:    http.StatusUnauthorized,
		Title:   http.StatusText(http.StatusUnauthorized),
		Message: "A valid authentication token is required.",
	}})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func requireEmptyDeleteBody(w http.ResponseWriter, r *http.Request) bool {
	var firstByte [1]byte
	if _, err := io.ReadFull(r.Body, firstByte[:]); err != io.EOF {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", "Request body is not supported in DELETE.")
		return false
	}
	return true
}

func writeNoContent(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}
