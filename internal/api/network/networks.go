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

type networkBody struct {
	ID                    string   `json:"id"`
	Name                  string   `json:"name"`
	Description           string   `json:"description"`
	ProjectID             string   `json:"project_id"`
	TenantID              string   `json:"tenant_id"`
	Status                string   `json:"status"`
	AdminStateUp          bool     `json:"admin_state_up"`
	Shared                bool     `json:"shared"`
	External              bool     `json:"router:external"`
	Subnets               []string `json:"subnets"`
	PortSecurity          bool     `json:"port_security_enabled"`
	Tags                  []string `json:"tags"`
	AvailabilityZoneHints []string `json:"availability_zone_hints"`
	AvailabilityZones     []string `json:"availability_zones"`
	IPv4AddressScope      *string  `json:"ipv4_address_scope"`
	IPv6AddressScope      *string  `json:"ipv6_address_scope"`
	IsDefault             *bool    `json:"is_default,omitempty"`
	MTU                   int      `json:"mtu"`
	QinQ                  bool     `json:"qinq"`
	VLANTransparent       bool     `json:"vlan_transparent"`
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
		isDefault = new(bool)
	}
	ipv4Scope, ipv6Scope := h.service.NetworkAddressScopes(network.ID)
	return networkBody{
		IPv4AddressScope:       optionalString(ipv4Scope),
		IPv6AddressScope:       optionalString(ipv6Scope),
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
		Tags:                   describeTags(network.Tags),
		AvailabilityZoneHints:  describeAvailabilityZoneHints(network.AvailabilityZoneHints),
		AvailabilityZones:      h.service.NetworkAvailabilityZones(network),
		IsDefault:              isDefault,
		MTU:                    network.MTU(),
		providerNetworkBody:    describeProviderNetwork(network.Segments, caller, target),
		standardAttributesBody: describeStandardAttributes(network.StandardAttributes),
	}
}

func (h handler) listNetworks(w http.ResponseWriter, r *http.Request, projectID string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The network list query is malformed.")
		return
	}
	for field := range query {
		switch field {
		case "id", "name", "description", "project_id", "tenant_id", "status", "admin_state_up", "mtu",
			"shared", "router:external", "limit", "marker", "page_reverse", "sort_key", "sort_dir",
			"tags", "tags-any", "not-tags", "not-tags-any", "fields",
			providerNetworkTypeField, providerPhysicalNetworkField, providerSegmentationIDField:
		default:
			writeError(w, http.StatusBadRequest, "BadRequest",
				"Network lists accept only id, name, description, project_id, tenant_id, status, admin_state_up, mtu, "+
					"shared, router:external, provider:network_type, provider:physical_network, "+
					"provider:segmentation_id, tags, tags-any, "+
					"not-tags, not-tags-any, fields, limit, marker, page_reverse, sort_key, and sort_dir query parameters.")
			return
		}
	}
	shared, err := parseSharedFilter(query["shared"])
	if err != nil {
		writeError(w, http.StatusBadRequest, "InvalidInput", err.Error())
		return
	}
	adminStates, ok := parseBooleanFilters(query["admin_state_up"])
	if !ok {
		writeError(w, http.StatusBadRequest, "InvalidInput", "The network list admin_state_up filter requires a boolean.")
		return
	}
	external, ok := parseBooleanFilters(query["router:external"])
	if !ok {
		writeError(w, http.StatusBadRequest, "InvalidInput", "The network list router:external filter requires a boolean.")
		return
	}
	provider, err := parseProviderFilter(query)
	if writeRequestError(w, err) {
		return
	}
	mtus, err := parseMTUFilter(query["mtu"])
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
		ProjectIDs:   query["project_id"],
		TenantIDs:    query["tenant_id"],
		Statuses:     query["status"],
		AdminStates:  adminStates,
		Shared:       shared,
		External:     external,
		MTUs:         mtus,
		Tags:         parseTagFilter(query),
		Provider:     provider,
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
	response := struct {
		Networks []any      `json:"networks"`
		Links    []pageLink `json:"networks_links,omitempty"`
	}{
		Networks: make([]any, 0, len(page.Items)),
		Links:    h.pageLinks(r, Path+"/networks", page.PageLinks),
	}
	for _, network := range page.Items {
		target, _ := h.service.NetworkTarget(projectID, network.ID)
		if caller.allowed("get_network", target) {
			response.Networks = append(response.Networks,
				selectFields(h.describeNetwork(network, projectID, caller, target), fields))
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) showNetwork(w http.ResponseWriter, r *http.Request, projectID string) {
	networkID := pathParam(r, "networkID")
	caller := h.policyCaller(r)
	target, found := h.service.NetworkTarget(projectID, networkID)
	network, err := h.service.GetDetail(caller.acting(projectID, target, found), networkID)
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
	if !caller.authorizeShow(w, "get_network", target) {
		return
	}
	fields := requestedFields(r.URL.Query())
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
