package network

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const getIPAvailabilityRule = "get_network_ip_availability"

type ipAvailabilityBody struct {
	NetworkID   string                     `json:"network_id"`
	NetworkName string                     `json:"network_name"`
	TenantID    string                     `json:"tenant_id"`
	ProjectID   string                     `json:"project_id"`
	TotalIPs    int                        `json:"total_ips"`
	UsedIPs     int                        `json:"used_ips"`
	Subnets     []subnetIPAvailabilityBody `json:"subnet_ip_availability"`
}

type subnetIPAvailabilityBody struct {
	SubnetID   string `json:"subnet_id"`
	SubnetName string `json:"subnet_name"`
	CIDR       string `json:"cidr"`
	IPVersion  int    `json:"ip_version"`
	TotalIPs   int    `json:"total_ips"`
	UsedIPs    int    `json:"used_ips"`
}

func describeIPAvailability(availability app.IPAvailability) ipAvailabilityBody {
	body := ipAvailabilityBody{
		NetworkID: availability.NetworkID, NetworkName: availability.NetworkName,
		TenantID: availability.ProjectID, ProjectID: availability.ProjectID,
		TotalIPs: availability.TotalIPs, UsedIPs: availability.UsedIPs,
		Subnets: make([]subnetIPAvailabilityBody, len(availability.Subnets)),
	}
	for i, subnet := range availability.Subnets {
		body.Subnets[i] = subnetIPAvailabilityBody(subnet)
	}
	return body
}

func (h handler) registerIPAvailabilities(router chi.Router) {
	router.Get(Path+"/network-ip-availabilities", h.withProject(h.listIPAvailabilities))
	router.Get(Path+"/network-ip-availabilities/{networkID}",
		h.withProject(h.showIPAvailability))
}

func (h handler) listIPAvailabilities(w http.ResponseWriter, r *http.Request, _ string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BadRequest", "The IP availability list query is malformed.")
		return
	}
	if rejectInvalidFilters(w, r.URL.RawQuery, ipAvailabilityFilters...) {
		return
	}
	sorts, err := parseSort(query, "network_id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "HTTPBadRequest", err.Error())
		return
	}
	availabilities := h.service.ListIPAvailabilities(app.IPAvailabilityFilter{
		NetworkIDs: query["network_id"], NetworkNames: query["network_name"],
		ProjectIDs: query["project_id"], TenantIDs: query["tenant_id"], IPVersions: query["ip_version"],
	})

	slices.SortStableFunc(availabilities, func(a, b app.IPAvailability) int {
		for _, key := range sorts {
			if result := strings.Compare(a.NetworkID, b.NetworkID); result != 0 {
				if key.Descending {
					return -result
				}
				return result
			}
		}
		return 0
	})

	response := struct {
		Availabilities []any `json:"network_ip_availabilities"`
	}{Availabilities: []any{}}
	fields := requestedFields(query)
	caller := h.policyCaller(r)
	for _, availability := range availabilities {
		if caller.allowed(getIPAvailabilityRule, policy.Target{"project_id": availability.ProjectID}) {
			response.Availabilities = append(response.Availabilities,
				selectFields(describeIPAvailability(availability), fields))
		}
	}
	writeJSON(w, http.StatusOK, response)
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
	}{Availability: selectFields(describeIPAvailability(found[0]), requestedFields(r.URL.Query()))})
}
