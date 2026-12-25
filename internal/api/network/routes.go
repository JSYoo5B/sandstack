package network

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/JSYoo5B/sandstack/internal/api/authtoken"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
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
	router.Get(Path+"/", h.withIdentity(h.listResources))
	router.Get(Path+"/security-groups", h.withProject(h.listSecurityGroups))
	router.Post(Path+"/security-groups", h.withProject(h.createSecurityGroup))
	router.Get(Path+"/security-groups/{groupID}", h.withProject(h.showSecurityGroup))
	router.Put(Path+"/security-groups/{groupID}", h.withProject(h.updateSecurityGroup))
	router.Delete(Path+"/security-groups/{groupID}", h.withProject(h.deleteSecurityGroup))
	router.Get(Path+"/security-group-rules", h.withProject(h.listSecurityGroupRules))
	router.Post(Path+"/security-group-rules", h.withProject(h.createSecurityGroupRule))
	router.Get(Path+"/security-group-rules/{ruleID}", h.withProject(h.showSecurityGroupRule))
	router.Put(Path+"/security-group-rules/{ruleID}", h.withProject(h.updateSecurityGroupRule))
	router.Delete(Path+"/security-group-rules/{ruleID}", h.withProject(h.deleteSecurityGroupRule))
	h.registerDefaultSecurityGroupRules(router)
	h.registerDefaultStatefulness(router)
	router.Get(Path+"/networks", h.withIdentity(h.listNetworks))
	router.Post(Path+"/networks", h.withProject(h.createNetwork))
	router.Get(Path+"/networks/{networkID}", h.withIdentity(withShowQuery(networkShowQuery, h.showNetwork)))
	router.Put(Path+"/networks/{networkID}", h.withProject(h.updateNetwork))
	router.Delete(Path+"/networks/{networkID}", h.withProject(h.deleteNetwork))
	router.Get(Path+"/subnets", h.withIdentity(h.listSubnets))
	router.Post(Path+"/subnets", h.withProject(h.createSubnet))
	router.Get(Path+"/subnets/{subnetID}", h.withIdentity(withShowQuery(subnetShowQuery, h.showSubnet)))
	router.Put(Path+"/subnets/{subnetID}", h.withProject(h.updateSubnet))
	router.Delete(Path+"/subnets/{subnetID}", h.withProject(h.deleteSubnet))
	router.Get(Path+"/ports", h.withProject(h.listPorts))
	router.Post(Path+"/ports", h.withProject(h.createPort))
	router.Get(Path+"/ports/{portID}", h.withProject(withShowQuery(portShowQuery, h.showPort)))
	router.Put(Path+"/ports/{portID}", h.withProject(h.updatePort))
	router.Delete(Path+"/ports/{portID}", h.withProject(h.deletePort))
	router.Get(Path+"/routers", h.withProject(h.listRouters))
	router.Post(Path+"/routers", h.withProject(h.createRouter))
	router.Get(Path+"/routers/{routerID}", h.withProject(h.showRouter))
	router.Put(Path+"/routers/{routerID}", h.withProject(h.updateRouter))
	router.Delete(Path+"/routers/{routerID}", h.withProject(h.deleteRouter))
	router.Get(Path+"/floatingips", h.withProject(h.listFloatingIPs))
	router.Post(Path+"/floatingips", h.withProject(h.createFloatingIP))
	router.Get(Path+"/floatingips/{floatingIPID}", h.withProject(h.showFloatingIP))
	router.Put(Path+"/floatingips/{floatingIPID}", h.withProject(h.updateFloatingIP))
	router.Delete(Path+"/floatingips/{floatingIPID}", h.withProject(h.deleteFloatingIP))
	router.Put(Path+"/routers/{routerID}/add_router_interface",
		h.withProject(h.changeRouterInterface(addRouterInterface)))
	router.Put(Path+"/routers/{routerID}/remove_router_interface",
		h.withProject(h.changeRouterInterface(removeRouterInterface)))
	router.Put(Path+"/routers/{routerID}/add_extraroutes",
		h.withProject(h.changeRouterRoutes("add_extraroutes", h.service.AddRouterRoutes)))
	router.Put(Path+"/routers/{routerID}/remove_extraroutes",
		h.withProject(h.changeRouterRoutes("remove_extraroutes", h.service.RemoveRouterRoutes)))
	for name, action := range map[string]app.ExternalGatewayAction{
		"add_external_gateways":    app.AddExternalGateways,
		"update_external_gateways": app.UpdateExternalGateways,
		"remove_external_gateways": app.RemoveExternalGateways,
	} {
		router.Put(Path+"/routers/{routerID}/"+name, h.withProject(h.changeExternalGateways(name, action)))
	}
	h.registerTags(router)
	router.Get(Path+"/availability_zones", h.withProject(h.listAvailabilityZones))
	h.registerQuotas(router)
	h.registerRBACPolicies(router)
	h.registerSubnetPools(router)
	h.registerAddressScopes(router)
	h.registerAddressGroups(router)
	h.registerQoS(router)
	h.registerAgents(router)
	h.registerSegments(router)
	h.registerTrunks(router)
	h.registerPortForwardings(router)
	h.registerPortBindings(router)
	h.registerIPAvailabilities(router)
	h.registerFloatingIPPools(router)
	h.registerAutoAllocatedTopology(router)
	h.registerFlavors(router)
	h.registerExtensions(router)
	h.registerCollectionMethods(router)
}

func (h handler) withProject(next projectHandler) http.HandlerFunc {
	return h.withIdentity(func(w http.ResponseWriter, r *http.Request, projectID string) {
		if projectID == "" {
			if h.answerWithoutProject(w, r) {
				return
			}
			writeError(w, http.StatusForbidden, "PolicyNotAuthorized", "A project-scoped token is required.")
			return
		}
		if projectID == app.NoProject && refuseCreateWithoutProject(w, r) {
			return
		}
		next(w, r, projectID)
	})
}

func (h handler) withIdentity(next projectHandler) http.HandlerFunc {
	return h.authenticated(func(w http.ResponseWriter, r *http.Request, projectID string) {
		if !checkLegacyRequest(w, r) {
			return
		}
		route, core := corePattern(r)
		// Pecan reads the parameters of every request, the older controllers those of most reads.
		// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L523-L545
		if (core || r.Method == http.MethodGet && readsQuery(r)) && !webob.IsUTF8Query(r.URL.RawQuery) {
			writeError(w, http.StatusInternalServerError, "HTTPInternalServerError",
				"Request Failed: internal server error while processing your request.")
			return
		}
		if core && !checkCoreBody(w, r, route) {
			return
		}
		if !extensionRoute(r.Method, chi.RouteContext(r.Context()).RoutePattern()) && !checkRevisionHeader(w, r) {
			return
		}
		if core {
			var send func()
			w, send = filterUserFields(w, r, route)
			defer send()
		}
		next(w, r, projectID)
	})
}

func (h handler) authenticated(next projectHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tokens := r.Header.Values("X-Auth-Token")
		if len(tokens) != 1 || tokens[0] == "" {
			writeUnauthorized(w)
			return
		}
		projectID, err := h.projectForToken(tokens[0])
		if errors.Is(err, appidentity.ErrProjectScopeRequired) {
			projectID = h.projectOfUnscoped(tokens[0])
		} else if err != nil || projectID == "" {
			writeUnauthorized(w)
			return
		}
		w.Header().Set("X-Openstack-Request-Id", h.newRequestID())
		next(w, r, projectID)
	}
}

type neutronError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Detail  string `json:"detail"`
}

func writeError(w http.ResponseWriter, status int, kind, message string) {
	writeJSON(w, status, struct {
		Error neutronError `json:"NeutronError"`
	}{Error: neutronError{Type: kind, Message: message}})
}

func writeUnauthorized(w http.ResponseWriter) {
	authtoken.WriteRefusal(w, "Keystone")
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
