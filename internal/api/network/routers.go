package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type routerBody struct {
	HA                     *bool                `json:"ha,omitempty"`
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
	QoSPolicyID      json.RawMessage       `json:"qos_policy_id,omitempty"`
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

type actedRouterBody struct {
	routerBody
	Distributed   bool    `json:"distributed"`
	GatewayPortID *string `json:"gw_port_id"`
	HA            bool    `json:"ha"`
	HAVRID        int     `json:"ha_vr_id"`
}

type actedRouterResponse struct {
	Router actedRouterBody `json:"router"`
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/v2/base.py#L258-L272
func (h handler) describeActedRouter(router domain.Router, caller policyCaller) actedRouterResponse {
	body := actedRouterBody{routerBody: h.describeRouter(router, caller), HA: true, HAVRID: router.HAVRID}
	if router.Gateway != nil {
		body.GatewayPortID = &router.Gateway.PortID
	}
	return actedRouterResponse{Router: body}
}

func (h handler) describeRouter(router domain.Router, caller policyCaller) routerBody {
	routes := make([]routerRouteBody, len(router.Routes))
	for i, route := range router.Routes {
		routes[i] = routerRouteBody{Destination: route.Destination.String(), NextHop: route.NextHop.String()}
	}
	var gateway *routerGatewayBody
	if router.Gateway != nil {
		gateway = &routerGatewayBody{
			NetworkID:        router.Gateway.NetworkID,
			EnableSNAT:       router.Gateway.EnableSNAT,
			ExternalFixedIPs: describeExternalFixedIPs(*router.Gateway),
			QoSPolicyID:      h.describeGatewayQoS(router),
		}
	}
	externalGateways := []routerGatewaysBody{}
	if gateway != nil {
		externalGateways = append(externalGateways, routerGatewaysBody{
			NetworkID: gateway.NetworkID, ExternalFixedIPs: gateway.ExternalFixedIPs,
		})
	}
	for _, extra := range router.ExtraGateways {
		externalGateways = append(externalGateways, routerGatewaysBody{
			NetworkID: extra.NetworkID, ExternalFixedIPs: describeExternalFixedIPs(extra),
		})
	}
	var ha *bool
	target, _ := h.service.RouterTarget(router.ID)
	if caller.allowed("get_router:ha", target) {
		enabled := true
		ha = &enabled
	}
	return routerBody{
		HA:                     ha,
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
		FlavorID:               router.FlavorID,
		EnableSNAT:             router.Gateway == nil || router.Gateway.EnableSNAT,
		ExternalGateways:       externalGateways,
		EnableDefaultRouteBFD:  router.DefaultRouteBFD,
		EnableDefaultRouteECMP: router.DefaultRouteECMP,
		standardAttributesBody: describeStandardAttributes(router.StandardAttributes),
	}
}

func describeExternalFixedIPs(gateway domain.RouterGateway) []externalFixedIPBody {
	bodies := []externalFixedIPBody{}
	for _, fixedIP := range gateway.FixedIPs() {
		bodies = append(bodies, externalFixedIPBody{SubnetID: fixedIP.SubnetID, IPAddress: fixedIP.Address.String()})
	}
	return bodies
}

// describeGatewayQoS reports the key when the gateway or its external network
// has a policy, as upstream does.
func (h handler) describeGatewayQoS(router domain.Router) json.RawMessage {
	if router.GatewayQoSPolicyID != "" {
		encoded, _ := json.Marshal(router.GatewayQoSPolicyID)
		return encoded
	}
	if h.service.NetworkHasQoSPolicy(router.Gateway.NetworkID) {
		return json.RawMessage("null")
	}
	return nil
}

type routerCreatePlan struct {
	params     createRouterParams
	owner      string
	attributes []app.PolicyAttribute
}

func (h handler) createRouter(w http.ResponseWriter, r *http.Request, projectID string) {
	caller := h.policyCaller(r)
	serveCreate(h, w, r, createSteps[routerCreatePlan, domain.Router, routerBody]{
		label:      "router",
		resource:   "router",
		collection: "routers",
		quota:      "router",
		owner:      func(plan routerCreatePlan) string { return plan.owner },
		plan: func(data []byte) (routerCreatePlan, bool) {
			if caller.rejectForeignProject(w, data, "router", projectID) {
				return routerCreatePlan{}, false
			}
			params, err := parseCreateRouter(data)
			if err != nil {
				writeRouterRequestError(w, err)
				return routerCreatePlan{}, false
			}
			owner, ok := caller.owner(projectID, params.requestOwnership)
			if !ok {
				writeError(w, http.StatusBadRequest, "BadRequest", "Router ownership must match the authenticated project.")
				return routerCreatePlan{}, false
			}
			caller.bindGatewayQoS(projectID, &params.gateway)
			return routerCreatePlan{params: params, owner: owner, attributes: routerFlagAttributes(data, true)}, true
		},
		authorize: func(plan routerCreatePlan) bool {
			var attributes []app.PolicyAttribute
			if plan.params.gateway.NetworkID != "" {
				attributes = routerGatewayPolicyAttributes(&plan.params.gateway)
			}
			attributes = append(attributes, plan.attributes...)
			target := policy.Target{"project_id": plan.owner, "tenant_id": plan.owner}
			return caller.authorizeCreate(w, "create_router", attributes, target)
		},
		create: func(plan routerCreatePlan) (domain.Router, error) {
			return h.service.CreateRouterWithOptions(
				plan.owner, plan.params.name, plan.params.description, plan.params.adminStateUp, plan.params.gateway,
				plan.params.availabilityZoneHints, plan.params.options,
			)
		},
		createAll: func(plans []routerCreatePlan) ([]domain.Router, error) {
			items := make([]app.RouterBulkItem, len(plans))
			for i, plan := range plans {
				items[i] = app.RouterBulkItem{
					ProjectID: plan.owner, Name: plan.params.name, Description: plan.params.description,
					AdminStateUp: plan.params.adminStateUp, Gateway: plan.params.gateway,
					AvailabilityZoneHints: plan.params.availabilityZoneHints,
					Options:               plan.params.options,
				}
			}
			return h.service.CreateRouters(items)
		},
		fail: func(_ routerCreatePlan, router domain.Router, err error) {
			if errors.Is(err, app.ErrRouterOverQuota) {
				writeError(w, http.StatusConflict, "OverQuota", "Quota exceeded for resources: ['router'].")
				return
			}
			if !writeAvailabilityZoneError(w, err) {
				writeRouterError(w, router.ID, err)
			}
		},
		describe: func(_ routerCreatePlan, router domain.Router) routerBody {
			return h.describeRouter(router, h.policyCaller(r))
		},
	})
}

func (h handler) listRouters(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "the router list query is malformed")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, "id", "revision_number", "name", "description", "project_id", "tenant_id", "admin_state_up",
		"enable_snat", "tags", "tags-any", "not-tags", "not-tags-any") {
		return
	}
	filter, err := parseRouterListQuery(query)
	if err != nil {
		kind := "BadRequest"
		if errors.As(err, new(booleanFilterError)) {
			kind = "InvalidInput"
		}
		writeError(w, http.StatusBadRequest, kind, err.Error())
		return
	}
	options, ok := parseLegacyListOptions(w, query, routerSortKeys...)
	if !ok {
		return
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	filter.AllProjects = caller.global
	page, err := h.service.ListRoutersPage(projectID, filter, app.RouterPageOptions{
		PageOptions: options,
	})
	if err != nil {
		writeRouterError(w, options.Marker, err)
		return
	}
	var shown []string
	response := struct {
		Routers []any      `json:"routers"`
		Links   []pageLink `json:"routers_links,omitempty"`
	}{
		Routers: make([]any, len(page.Items)),
	}
	response.Routers = response.Routers[:0]
	for _, router := range page.Items {
		target, _ := h.service.RouterTarget(router.ID)
		if caller.allowed("get_router", target) {
			shown = append(shown, router.ID)
			response.Routers = append(response.Routers, selectFields(h.describeRouter(router, caller), fields))
		}
	}
	response.Links = h.shownLinks(r, Path+"/routers", shown)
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
	writeJSON(w, http.StatusOK, struct {
		Router any `json:"router"`
	}{Router: selectFields(h.describeRouter(router, h.policyCaller(r)), requestedFields(r.URL.Query()))})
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
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	routerID := pathParam(r, "routerID")
	var attributes []app.PolicyAttribute
	if changes.Gateway != nil {
		attributes = routerGatewayPolicyAttributes(changes.Gateway)
	}
	attributes = append(attributes, routerFlagAttributes(data, false)...)
	if changes.Gateway != nil {
		h.policyCaller(r).bindGatewayQoS(projectID, changes.Gateway)
	}
	acting, ok := h.authorizeRouterChange(w, r, projectID, routerID, "update_router", attributes)
	if !ok {
		return
	}
	router, err := h.service.UpdateRouter(acting, routerID, changes, ifMatch)
	if err != nil {
		if writeAvailabilityZoneError(w, err) {
			return
		}
		writeRouterError(w, routerID, err)
		return
	}
	writeJSON(w, http.StatusOK, routerResponse{Router: h.describeRouter(router, h.policyCaller(r))})
}

func (h handler) deleteRouter(w http.ResponseWriter, r *http.Request, projectID string) {
	if !requireEmptyDeleteBody(w, r) {
		return
	}
	w, ifMatch, ok := constrainRevision(w, r)
	if !ok {
		return
	}
	routerID := pathParam(r, "routerID")
	acting, ok := h.authorizeRouterChange(w, r, projectID, routerID, "delete_router", nil)
	if !ok {
		return
	}
	if err := h.service.DeleteRouter(acting, routerID, ifMatch); err != nil {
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

func routerFlagAttributes(data []byte, create bool) []app.PolicyAttribute {
	fields, err := readCreateFields(data, "router")
	if err != nil {
		return nil
	}
	var attributes []app.PolicyAttribute
	for _, name := range []string{"enable_default_route_bfd", "enable_default_route_ecmp", "ha", "flavor_id"} {
		value, sent := fields[name]
		defaultsToNull := strings.HasPrefix(name, "enable_default_route_")
		if sent && !(create && defaultsToNull && isNull(value)) {
			attributes = append(attributes, app.PolicyAttribute{Name: name})
		}
	}
	return attributes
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
	if writeAvailabilityZoneError(w, err) || writeDescriptionError(w, err) || writeRequestError(w, err) {
		return
	}
	var gatewayErr routerGatewayFieldError
	var routeErr routerRouteFieldError
	if errors.As(err, &gatewayErr) || errors.As(err, &routeErr) {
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
		writeError(w, http.StatusConflict, "RouterInUse", err.Error())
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
	if errors.Is(err, app.ErrRouterHARequired) {
		writeError(w, http.StatusBadRequest, "InvalidInput",
			"Invalid input for operation: Provider ovn does not support ha=False.")
		return
	}
	if errors.Is(err, app.ErrFlavoredRouterHA) {
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+
			"Changing the 'ha' and 'distributed' attributes on a router associated with a flavor is not supported.")
		return
	}
	var gatewayRefusal *app.GatewayError
	if errors.As(err, &gatewayRefusal) {
		writeError(w, http.StatusInternalServerError, gatewayRefusal.Kind, gatewayRefusal.Message)
		return
	}
	if errors.As(err, new(*app.FlavorError)) {
		writeFlavorError(w, err)
		return
	}
	if writeRouterGatewayError(w, err) {
		return
	}
	writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to process the router request.")
}

func writeRouterGatewayError(w http.ResponseWriter, err error) bool {
	if writeIPAMError(w, err) || writeQoSAttachmentError(w, err) {
		return true
	}
	var missing *app.NetworkNotFoundError
	var missingSubnet *app.FixedIPSubnetNotFoundError
	var foreignSubnet *app.FixedIPSubnetError
	var subnetGateway *app.RouterGatewaySubnetGatewayIPError
	switch {
	case errors.As(err, &missing):
		writeNetworkNotFound(w, missing.ID)
	case errors.As(err, &missingSubnet):
		writeError(w, http.StatusNotFound, "SubnetNotFound",
			fmt.Sprintf("Subnet %s could not be found.", missingSubnet.SubnetID))
	case errors.As(err, &foreignSubnet), errors.Is(err, app.ErrFixedIPRequiresSubnets),
		errors.Is(err, app.ErrFixedIPSelector):
		writeError(w, http.StatusBadRequest, "InvalidInput", "Invalid input for operation: "+err.Error()+".")
	case errors.As(err, &subnetGateway):
		writeError(w, http.StatusBadRequest, "BadRequest", "Bad router request: "+err.Error()+".")
	case errors.Is(err, app.ErrPortIPAlreadyAllocated):
		writeError(w, http.StatusConflict, "IpAddressAlreadyAllocated", err.Error())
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
