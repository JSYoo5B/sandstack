package compute

import (
	"maps"
	"net/http"
	"slices"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

type availabilityZoneBody struct {
	Name  string                    `json:"zoneName"`
	State availabilityZoneStateBody `json:"zoneState"`
	Hosts *struct{}                 `json:"hosts"`
}

type availabilityZoneStateBody struct {
	Available bool `json:"available"`
}

func (h handler) listAvailabilityZones(w http.ResponseWriter, _ *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:os-availability-zone:list", policy.Target{}) {
		return
	}
	zones := h.service.ListAvailabilityZones()
	items := make([]availabilityZoneBody, len(zones))
	for i, zone := range zones {
		items[i] = availabilityZoneBody{
			Name:  zone.Name,
			State: availabilityZoneStateBody{Available: zone.Available},
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Zones []availabilityZoneBody `json:"availabilityZoneInfo"`
	}{Zones: items})
}

type availabilityZoneDetailBody struct {
	Name  string                                        `json:"zoneName"`
	State availabilityZoneStateBody                     `json:"zoneState"`
	Hosts map[string]map[string]availabilityServiceBody `json:"hosts"`
}

type availabilityServiceBody struct {
	Available bool   `json:"available"`
	Active    bool   `json:"active"`
	UpdatedAt string `json:"updated_at"`
}

// The detail view groups the enabled services by zone, including the internal
// zone that the summary hides. A zone without one reports no hosts.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/availability_zone.py#L63-L113
func (h handler) listAvailabilityZonesDetailed(w http.ResponseWriter, _ *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:os-availability-zone:detail", policy.Target{}) {
		return
	}
	services := h.service.ListComputeServices()
	enabled := map[string]map[string]map[string]availabilityServiceBody{}
	for _, service := range services {
		if service.Disabled {
			continue
		}
		hosts := enabled[service.Zone]
		if hosts == nil {
			hosts = map[string]map[string]availabilityServiceBody{}
			enabled[service.Zone] = hosts
		}
		if hosts[service.Host] == nil {
			hosts[service.Host] = map[string]availabilityServiceBody{}
		}
		hosts[service.Host][service.Binary] = availabilityServiceBody{
			Available: service.Up(), Active: true, UpdatedAt: service.UpdatedAt.Format(actionTimeLayout),
		}
	}
	items := []availabilityZoneDetailBody{}
	for _, zone := range slices.Sorted(maps.Keys(enabled)) {
		items = append(items, availabilityZoneDetailBody{
			Name: zone, State: availabilityZoneStateBody{Available: true}, Hosts: enabled[zone],
		})
	}
	unavailable := []string{}
	for _, service := range services {
		if enabled[service.Zone] == nil && !slices.Contains(unavailable, service.Zone) {
			unavailable = append(unavailable, service.Zone)
		}
	}
	slices.Sort(unavailable)
	for _, zone := range unavailable {
		items = append(items, availabilityZoneDetailBody{Name: zone})
	}
	writeJSON(w, http.StatusOK, struct {
		Zones []availabilityZoneDetailBody `json:"availabilityZoneInfo"`
	}{Zones: items})
}
