package network

import (
	"math/big"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	getIPAvailabilityRule = "get_network_ip_availability"
	ipAvailabilitiesPath  = Path + "/network-ip-availabilities"
)

type ipAvailabilityBody struct {
	NetworkID   string                     `json:"network_id"`
	NetworkName string                     `json:"network_name"`
	TenantID    string                     `json:"tenant_id"`
	ProjectID   string                     `json:"project_id"`
	TotalIPs    *big.Int                   `json:"total_ips"`
	UsedIPs     int                        `json:"used_ips"`
	Subnets     []subnetIPAvailabilityBody `json:"subnet_ip_availability"`
	Details     ipAvailabilityDetailsBody  `json:"ip_availability_details"`
}

type subnetIPAvailabilityBody struct {
	SubnetID   string   `json:"subnet_id"`
	SubnetName string   `json:"subnet_name"`
	CIDR       string   `json:"cidr"`
	IPVersion  int      `json:"ip_version"`
	TotalIPs   *big.Int `json:"total_ips"`
	UsedIPs    int      `json:"used_ips"`

	Details ipAvailabilityDetailsBody `json:"ip_availability_details"`
}

type ipAvailabilityDetailsBody struct {
	TotalInSubnet *big.Int `json:"total_ips_in_subnet"`
	TotalInPools  *big.Int `json:"total_ips_in_allocation_pool"`
	UsedInSubnet  int      `json:"used_ips_in_subnet"`
	UsedInPools   int      `json:"used_ips_in_allocation_pool"`
}

func describeIPAvailability(availability app.IPAvailability) ipAvailabilityBody {
	body := ipAvailabilityBody{
		NetworkID: availability.NetworkID, NetworkName: availability.NetworkName,
		TenantID: availability.ProjectID, ProjectID: availability.ProjectID,
		TotalIPs: availability.TotalIPs, UsedIPs: availability.UsedIPs,
		Subnets: make([]subnetIPAvailabilityBody, len(availability.Subnets)),
		Details: ipAvailabilityDetailsBody(availability.Details),
	}
	for i, subnet := range availability.Subnets {
		body.Subnets[i] = subnetIPAvailabilityBody{
			SubnetID: subnet.SubnetID, SubnetName: subnet.SubnetName, CIDR: subnet.CIDR,
			IPVersion: subnet.IPVersion, TotalIPs: subnet.TotalIPs, UsedIPs: subnet.UsedIPs,
			Details: ipAvailabilityDetailsBody(subnet.Details),
		}
	}
	return body
}

func (h handler) registerIPAvailabilities(router chi.Router) {
	router.Get(ipAvailabilitiesPath, h.withProject(h.listIPAvailabilities))
	router.Get(Path+"/network-ip-availabilities/{networkID}",
		h.withProject(h.showIPAvailability))
}

func (h handler) listIPAvailabilities(w http.ResponseWriter, r *http.Request, _ string) {
	query, err := webob.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The IP availability list query is malformed.")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, ipAvailabilityFilters...) {
		return
	}
	options, ok := parseLegacyListOptions(w, query, "network_id")
	if !ok {
		return
	}
	availabilities := h.service.ListIPAvailabilities(app.IPAvailabilityFilter{
		NetworkIDs: query["network_id"], NetworkNames: query["network_name"],
		ProjectIDs: query["project_id"], TenantIDs: query["tenant_id"], IPVersions: query["ip_version"],
	})

	slices.SortStableFunc(availabilities, func(a, b app.IPAvailability) int {
		for _, key := range options.Sort {
			if result := strings.Compare(a.NetworkID, b.NetworkID); result != 0 {
				if key.Descending {
					return -result
				}
				return result
			}
		}
		return 0
	})

	caller := h.policyCaller(r)
	availabilities = slices.DeleteFunc(availabilities, func(availability app.IPAvailability) bool {
		return !caller.allowed(getIPAvailabilityRule, policy.Target{"project_id": availability.ProjectID})
	})
	availabilities, links := pageIPAvailabilities(availabilities, options)
	response := struct {
		Availabilities []any      `json:"network_ip_availabilities"`
		Links          []pageLink `json:"network_ip_availabilities_links,omitempty"`
	}{Availabilities: []any{}, Links: h.pageLinks(r, ipAvailabilitiesPath, links)}
	fields := requestedFields(query)
	for _, availability := range availabilities {
		response.Availabilities = append(response.Availabilities,
			selectFields(describeIPAvailability(availability), fields))
	}
	writeJSON(w, http.StatusOK, response)
}

// Neutron pages this list after reading it whole, by network ID. An unknown
// marker selects nothing, and a marker without a limit is ignored.
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L245-L281
func pageIPAvailabilities(
	items []app.IPAvailability, options app.PageOptions,
) ([]app.IPAvailability, app.PageLinks) {
	if options.Limit <= 0 {
		return items, app.PageLinks{}
	}
	index := 0
	if options.Reverse {
		index = len(items)
	}
	if options.Marker != "" {
		index = slices.IndexFunc(items, func(item app.IPAvailability) bool {
			return item.NetworkID == options.Marker
		})
	}
	switch {
	case options.Marker != "" && index < 0:
		items = nil
	case options.Reverse:
		items = items[max(index-options.Limit, 0):index]
	default:
		if options.Marker != "" {
			index++
		}
		items = items[index : index+min(options.Limit, len(items)-index)]
	}
	full := len(items) >= options.Limit
	links := app.PageLinks{Next: full || options.Reverse, Previous: full || !options.Reverse}
	if len(items) > 0 {
		links.NextMarker, links.PreviousMarker = items[len(items)-1].NetworkID, items[0].NetworkID
	}
	return items, links
}

func (h handler) showIPAvailability(w http.ResponseWriter, r *http.Request, _ string) {
	networkID := pathParam(r, "networkID")
	found := h.service.ListIPAvailabilities(app.IPAvailabilityFilter{NetworkIDs: []string{networkID}})
	if len(found) == 0 {
		writeNetworkNotFound(w, networkID)
		return
	}
	target := policy.Target{"project_id": found[0].ProjectID}
	if !h.policyCaller(r).authorizeShow(w, getIPAvailabilityRule, target) {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Availability any `json:"network_ip_availability"`
	}{Availability: selectFields(describeIPAvailability(found[0]), requestedFields(webob.Query(r.URL.RawQuery)))})
}
