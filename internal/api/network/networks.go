package network

import (
	"errors"
	"fmt"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

type networkBody struct {
	ID                    string    `json:"id"`
	Name                  string    `json:"name"`
	Description           string    `json:"description"`
	ProjectID             string    `json:"project_id"`
	TenantID              string    `json:"tenant_id"`
	Status                string    `json:"status"`
	AdminStateUp          bool      `json:"admin_state_up"`
	Shared                bool      `json:"shared"`
	External              bool      `json:"router:external"`
	Subnets               []string  `json:"subnets"`
	PortSecurity          bool      `json:"port_security_enabled"`
	Tags                  *[]string `json:"tags,omitempty"`
	AvailabilityZoneHints []string  `json:"availability_zone_hints"`
	AvailabilityZones     []string  `json:"availability_zones"`
	IPv4AddressScope      *string   `json:"ipv4_address_scope"`
	IPv6AddressScope      *string   `json:"ipv6_address_scope"`
	IsDefault             *bool     `json:"is_default,omitempty"`
	L2Adjacency           bool      `json:"l2_adjacency"`
	MTU                   int       `json:"mtu"`
	QinQ                  bool      `json:"qinq"`
	VLANTransparent       bool      `json:"vlan_transparent"`
	QoSPolicyID           *string   `json:"qos_policy_id"`
	providerNetworkBody
	standardAttributesBody
}

type networkResponse struct {
	Network networkBody `json:"network"`
}

func (h handler) describeNetwork(
	network domain.Network, projectID string, caller policyCaller, target policy.Target,
) networkBody {
	subnets := network.SubnetIDs
	if subnets == nil {
		subnets = []string{}
	}
	var isDefault *bool
	if network.External {
		isDefault = &network.IsDefault
	}
	ipv4Scope, ipv6Scope := h.service.NetworkAddressScopes(network.ID)
	return networkBody{
		IPv4AddressScope:       optionalString(ipv4Scope),
		IPv6AddressScope:       optionalString(ipv6Scope),
		L2Adjacency:            h.service.NetworkL2Adjacent(network.ID),
		ID:                     network.ID,
		Name:                   network.Name,
		Description:            network.Description,
		ProjectID:              network.ProjectID,
		TenantID:               network.ProjectID,
		Status:                 network.Status(),
		AdminStateUp:           !network.AdminDown,
		Shared:                 h.service.NetworkShared(projectID, network.ID),
		External:               network.External,
		Subnets:                subnets,
		PortSecurity:           !network.PortSecurityDisabled,
		Tags:                   describeShownTags(network.Tags, caller.allowed(networkTagsRule, target)),
		AvailabilityZoneHints:  describeAvailabilityZoneHints(network.AvailabilityZoneHints),
		AvailabilityZones:      h.service.NetworkAvailabilityZones(network),
		IsDefault:              isDefault,
		MTU:                    network.MTU(),
		QinQ:                   network.QinQ,
		VLANTransparent:        network.VLANTransparent,
		QoSPolicyID:            optionalString(network.QoSPolicyID),
		providerNetworkBody:    describeProviderNetwork(network.Segments, caller, target),
		standardAttributesBody: describeStandardAttributes(network.StandardAttributes),
	}
}

func (h handler) listNetworks(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The network list query is malformed.")
		return
	}
	if rejectFilters(w, r.URL.RawQuery, networkFilterConverters, networkFilters...) {
		return
	}
	shared, err := parseSharedFilter(query["shared"])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	adminStates, err := parseNativeBooleanFilters(query["admin_state_up"])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	external, err := parseNativeBooleanFilters(query["router:external"])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	transparent, err := parseNativeBooleanFilters(query[vlanTransparentField])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	qinq, err := parseNativeBooleanFilters(query[qinqField])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	if _, err := parseNativeBooleanFilters(query["is_default"]); err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	provider, err := parseProviderFilter(query)
	if writeRequestError(w, err) {
		return
	}
	mtus, err := parseIntegerFilter(query["mtu"])
	if writeRequestError(w, err) {
		return
	}
	options, err := parsePageOptions(query)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", err.Error())
		return
	}
	options.Sort, err = parseSort(query, networkSortKeys...)
	if err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return
	}
	filter := app.ListFilter{
		IDs:          query["id"],
		Names:        query["name"],
		Descriptions: query["description"],
		Revisions:    parseRevisionFilter(query),
		ProjectIDs:   query["project_id"],
		TenantIDs:    query["tenant_id"],
		Statuses:     query["status"],
		AdminStates:  adminStates,
		Shared:       shared,
		External:     external,
		MTUs:         mtus,

		VLANTransparent: transparent,
		QinQ:            qinq,

		Tags:     parseTagFilter(query),
		Provider: provider,
	}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	filter.AllProjects = caller.global
	page, err := h.service.GetListPage(projectID, filter, app.NetworkPageOptions{
		PageOptions: options,
	})
	if errors.Is(err, app.ErrListUnavailable) {
		writeError(w, http.StatusServiceUnavailable, "ServiceUnavailable", "The service is unavailable.")
		return
	}
	if errors.Is(err, app.ErrNetworkNotFound) {
		writeNetworkNotFound(w, options.Marker)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to list the networks.")
		return
	}
	var shown []string
	response := struct {
		Networks []any      `json:"networks"`
		Links    []pageLink `json:"networks_links,omitempty"`
	}{
		Networks: make([]any, 0, len(page.Items)),
	}
	tagsShown := false
	for i, network := range page.Items {
		target, _ := h.service.NetworkTarget(projectID, network.ID)
		if i == 0 {
			tagsShown = caller.allowed(networkTagsRule, target)
		}
		if caller.allowed("get_network", target) {
			shown = append(shown, network.ID)
			body := h.describeNetwork(network, projectID, caller, target)
			body.Tags = describeShownTags(network.Tags, tagsShown)
			response.Networks = append(response.Networks, selectFields(body, fields))
		}
	}
	response.Links = h.shownLinks(r, Path+"/networks", shown)
	writeJSON(w, http.StatusOK, response)
}

func (h handler) showNetwork(w http.ResponseWriter, r *http.Request, projectID string) {
	networkID := pathParam(r, "networkID")
	caller := h.policyCaller(r)
	target, found := h.service.NetworkTarget(projectID, networkID)
	acting := caller.acting(projectID, target, found)
	if _, err := h.service.Get(acting, networkID); err == nil && !caller.authorizeShow(w, "get_network", target) {
		return
	}
	network, err := h.service.GetDetail(acting, networkID)
	if errors.Is(err, app.ErrDetailUnavailable) {
		writeError(w, http.StatusServiceUnavailable, "ServiceUnavailable", "The service is unavailable.")
		return
	}
	if errors.Is(err, app.ErrNetworkNotFound) {
		writeNetworkNotFound(w, networkID)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "HTTPInternalServerError", "Unable to read the network.")
		return
	}
	fields := requestedFields(webob.Query(r.URL.RawQuery))
	writeJSON(w, http.StatusOK, struct {
		Network any `json:"network"`
	}{Network: selectFields(h.describeNetwork(network, projectID, caller, target), fields)})
}

func writeNetworkNotFound(w http.ResponseWriter, networkID string) {
	writeError(w, http.StatusNotFound, "NetworkNotFound",
		fmt.Sprintf("Network %s could not be found.", networkID))
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
