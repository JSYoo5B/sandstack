package network

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type routerBody struct {
	ID                     string               `json:"id"`
	Name                   string               `json:"name"`
	Description            string               `json:"description"`
	ProjectID              string               `json:"project_id"`
	TenantID               string               `json:"tenant_id"`
	AdminStateUp           bool                 `json:"admin_state_up"`
	Status                 string               `json:"status"`
	ExternalGatewayInfo    *routerGatewayBody   `json:"external_gateway_info"`
	Routes                 []routerRouteBody    `json:"routes"`
	Tags                   []string             `json:"tags"`
	AvailabilityZoneHints  []string             `json:"availability_zone_hints"`
	AvailabilityZones      []string             `json:"availability_zones"`
	EnableDefaultRouteBFD  bool                 `json:"enable_default_route_bfd"`
	EnableDefaultRouteECMP bool                 `json:"enable_default_route_ecmp"`
	EnableSNAT             bool                 `json:"enable_snat"`
	ExternalGateways       []routerGatewaysBody `json:"external_gateways"`
	FlavorID               *string              `json:"flavor_id"`
	standardAttributesBody
}

type routerGatewaysBody struct {
	NetworkID        string                `json:"network_id"`
	ExternalFixedIPs []externalFixedIPBody `json:"external_fixed_ips"`
}

type routerGatewayBody struct {
	NetworkID        string                `json:"network_id"`
	EnableSNAT       bool                  `json:"enable_snat"`
	ExternalFixedIPs []externalFixedIPBody `json:"external_fixed_ips"`
}

type externalFixedIPBody struct {
	SubnetID  string `json:"subnet_id"`
	IPAddress string `json:"ip_address"`
}

type routerRouteBody struct {
	Destination string `json:"destination"`
	NextHop     string `json:"nexthop"`
}

type routerResponse struct {
	Router routerBody `json:"router"`
}

func (h handler) describeRouter(router domain.Router) routerBody {
	routes := make([]routerRouteBody, len(router.Routes))
	for i, route := range router.Routes {
		routes[i] = routerRouteBody{Destination: route.Destination.String(), NextHop: route.NextHop.String()}
	}
	var gateway *routerGatewayBody
	if router.Gateway != nil {
		gateway = &routerGatewayBody{
			NetworkID:        router.Gateway.NetworkID,
			EnableSNAT:       router.Gateway.EnableSNAT,
			ExternalFixedIPs: []externalFixedIPBody{},
		}
		if router.Gateway.Address.IsValid() {
			gateway.ExternalFixedIPs = append(gateway.ExternalFixedIPs, externalFixedIPBody{
				SubnetID: router.Gateway.SubnetID, IPAddress: router.Gateway.Address.String(),
			})
		}
	}
	externalGateways := []routerGatewaysBody{}
	if gateway != nil {
		externalGateways = append(externalGateways, routerGatewaysBody{
			NetworkID: gateway.NetworkID, ExternalFixedIPs: gateway.ExternalFixedIPs,
		})
	}
	return routerBody{
		ID:                     router.ID,
		Name:                   router.Name,
		Description:            router.Description,
		ProjectID:              router.ProjectID,
		TenantID:               router.ProjectID,
		AdminStateUp:           router.AdminStateUp,
		Status:                 "ACTIVE",
		ExternalGatewayInfo:    gateway,
		Routes:                 routes,
		Tags:                   describeTags(router.Tags),
		AvailabilityZoneHints:  describeAvailabilityZoneHints(router.AvailabilityZoneHints),
		AvailabilityZones:      h.service.RouterAvailabilityZones(router),
		EnableSNAT:             router.Gateway == nil || router.Gateway.EnableSNAT,
		ExternalGateways:       externalGateways,
		standardAttributesBody: describeStandardAttributes(router.StandardAttributes),
	}
}

func (h handler) createRouter(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "router")
	if !ok {
		return
	}
	params, err := parseCreateRouter(data)
	if err != nil {
		writeRouterRequestError(w, err)
		return
	}
	caller := h.policyCaller(r)
	owner, ok := caller.owner(projectID, params.requestOwnership)
	if !ok {
		writeError(w, http.StatusBadRequest, "BadRequest", "Router ownership must match the authenticated project.")
		return
	}
	var attributes []app.PolicyAttribute
	if params.gateway.NetworkID != "" {
		attributes = routerGatewayPolicyAttributes(&params.gateway)
	}
	if h.service.WithinQuota("router", owner, 1) &&
		!caller.authorizeCreate(w, "create_router", attributes, policy.Target{"project_id": owner, "tenant_id": owner}) {
		return
	}
	router, err := h.service.CreateRouterWithHints(
		owner, params.name, params.description, params.adminStateUp, params.gateway,
		params.availabilityZoneHints,
	)
	if errors.Is(err, app.ErrRouterOverQuota) {
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['router'].")
		return
	}
	if writeAvailabilityZoneError(w, err) {
		return
	}
	if err != nil {
		writeRouterError(w, router.ID, err)
		return
	}
	writeJSON(w, http.StatusCreated, routerResponse{Router: h.describeRouter(router)})
}

func (h handler) listRouters(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "the router list query is malformed")
		return
	}
	filter, err := parseRouterListQuery(query)
	if err != nil {
		kind := "BadRequest"
		if errors.Is(err, errRouterListAdminState) {
			kind = "InvalidInput"
		}
		writeError(w, http.StatusBadRequest, kind, err.Error())
		return
	}
	options, err := parsePageOptions(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	order, err := parseRouterListOrder(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	caller := h.policyCaller(r)
	filter.AllProjects = caller.global
	page, err := h.service.ListRoutersPage(projectID, filter, app.RouterPageOptions{
		PageOptions: options, Order: order,
	})
	if err != nil {
		writeRouterError(w, options.Marker, err)
		return
	}
	response := struct {
		Routers []routerBody `json:"routers"`
		Links   []pageLink   `json:"routers_links,omitempty"`
	}{
		Routers: make([]routerBody, len(page.Items)),
		Links:   h.pageLinks(r, Path+"/routers", page.PageLinks),
	}
	response.Routers = response.Routers[:0]
	for _, router := range page.Items {
		target, _ := h.service.RouterTarget(router.ID)
		if caller.allowed("get_router", target) {
			response.Routers = append(response.Routers, h.describeRouter(router))
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) showRouter(w http.ResponseWriter, r *http.Request, projectID string) {
	routerID := pathParam(r, "routerID")
	caller := h.policyCaller(r)
	target, found := h.service.RouterTarget(routerID)
	router, err := h.service.GetRouter(caller.acting(projectID, target, found), routerID)
	if err != nil {
		writeRouterError(w, routerID, err)
		return
	}
	if !caller.authorizeShow(w, "get_router", target) {
		return
	}
	writeJSON(w, http.StatusOK, routerResponse{Router: h.describeRouter(router)})
}

func (h handler) updateRouter(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readCreateBody(w, r, "router")
	if !ok {
		return
	}
	var changes app.RouterUpdate
	if err := parseRouterFields(data, &changes, nil); err != nil {
		writeRouterRequestError(w, err)
		return
	}
	routerID := pathParam(r, "routerID")
	var attributes []app.PolicyAttribute
	if changes.Gateway != nil {
		attributes = routerGatewayPolicyAttributes(changes.Gateway)
	}
	acting, ok := h.authorizeRouterChange(w, r, projectID, routerID, "update_router", attributes)
	if !ok {
		return
	}
	router, err := h.service.UpdateRouter(acting, routerID, changes)
	if err != nil {
		writeRouterError(w, routerID, err)
		return
	}
	writeJSON(w, http.StatusOK, routerResponse{Router: h.describeRouter(router)})
}

func (h handler) deleteRouter(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	routerID := pathParam(r, "routerID")
	acting, ok := h.authorizeRouterChange(w, r, projectID, routerID, "delete_router", nil)
	if !ok {
		return
	}
	if err := h.service.DeleteRouter(acting, routerID); err != nil {
		writeRouterError(w, routerID, err)
		return
	}
	writeNoContent(w)
}

func routerGatewayPolicyAttributes(gateway *app.RouterGatewayUpdate) []app.PolicyAttribute {
	attribute := app.PolicyAttribute{Name: "external_gateway_info"}
	if gateway.NetworkID != "" {
		attribute.Keys = []string{"network_id"}
	}
	if gateway.ExternalFixedIPs != nil {
		attribute.Keys = append(attribute.Keys, "external_fixed_ips")
	}
	if gateway.EnableSNAT != nil {
		attribute.Keys = append(attribute.Keys, "enable_snat")
	}
	return []app.PolicyAttribute{attribute}
}

func (h handler) authorizeRouterChange(
	w http.ResponseWriter, r *http.Request, projectID, routerID, action string, attributes []app.PolicyAttribute,
) (string, bool) {
	caller := h.policyCaller(r)
	target, found := h.service.RouterTarget(routerID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.GetRouter(acting, routerID); err != nil {
		writeRouterError(w, routerID, err)
		return "", false
	}
	if !caller.authorizeChange(w, action, "get_router", attributes, target) {
		return "", false
	}
	return acting, true
}

func (h handler) authorizeRouterAction(
	w http.ResponseWriter, r *http.Request, projectID, routerID, action string,
) (string, bool) {
	caller := h.policyCaller(r)
	target, found := h.service.RouterTarget(routerID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.GetRouter(acting, routerID); err != nil {
		writeRouterError(w, routerID, err)
		return "", false
	}
	if !caller.authorizeMemberAction(w, action, "get_router", target) {
		return "", false
	}
	return acting, true
}

func writeRouterRequestError(w http.ResponseWriter, err error) {
	if writeAvailabilityZoneError(w, err) || writeDescriptionError(w, err) {
		return
	}
	var gatewayErr routerGatewayFieldError
	if errors.As(err, &gatewayErr) {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return
	}
	var booleanErr booleanFilterError
	if errors.As(err, &booleanErr) {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
}

func writeRouterError(w http.ResponseWriter, routerID string, err error) {
	if errors.Is(err, app.ErrRouterNotFound) {
		writeError(w, http.StatusNotFound, "RouterNotFound", fmt.Sprintf("Router %s could not be found", routerID))
		return
	}
	if errors.Is(err, app.ErrRouterInUse) {
		writeError(w, http.StatusConflict, "RouterInUse", "Remove the router interfaces before deleting the router.")
		return
	}
	if errors.Is(err, app.ErrInvalidRouterRoutes) {
		writeError(w, http.StatusBadRequest, "InvalidRoutes", err.Error())
		return
	}
	if errors.Is(err, app.ErrRouterRouteOverQuota) {
		writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['router_route'].")
		return
	}
	if writeRouterGatewayError(w, err) {
		return
	}
	writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to process the router request.")
}

func writeRouterGatewayError(w http.ResponseWriter, err error) bool {
	if writeIPAMError(w, err) {
		return true
	}
	var missing *app.NetworkNotFoundError
	var missingSubnet *app.RouterGatewaySubnetNotFoundError
	var foreignSubnet *app.RouterGatewayFixedIPSubnetError
	var subnetGateway *app.RouterGatewaySubnetGatewayIPError
	switch {
	case errors.As(err, &missing):
		writeNetworkNotFound(w, missing.ID)
	case errors.As(err, &missingSubnet):
		writeError(w, http.StatusNotFound, "SubnetNotFound",
			fmt.Sprintf("Subnet %s could not be found.", missingSubnet.SubnetID))
	case errors.As(err, &foreignSubnet), errors.Is(err, app.ErrRouterGatewayFixedIPRequiresSubnets),
		errors.Is(err, app.ErrRouterGatewayFixedIPSelector):
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+err.Error()+".")
	case errors.As(err, &subnetGateway):
		writeError(w, http.StatusBadRequest, "BadRequest", "Bad router request: "+err.Error()+".")
	case errors.Is(err, app.ErrPortIPAlreadyAllocated):
		writeError(w, http.StatusConflict, "IpAddressAlreadyAllocated", err.Error())
	case errors.Is(err, app.ErrRouterGatewayMultipleFixedIPs):
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
	case errors.Is(err, app.ErrNetworkNotExternal):
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
	case errors.Is(err, app.ErrRouterSubnetAttached), errors.Is(err, app.ErrRouterSubnetOverlap):
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
	case errors.Is(err, app.ErrRouterGatewayInUseByFloatingIP):
		writeError(w, http.StatusConflict, "RouterExternalGatewayInUseByFloatingIp", err.Error())
	default:
		return false
	}
	return true
}
