package compute

import (
	"net/http"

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

func (h handler) listAvailabilityZonesDetailed(w http.ResponseWriter, _ *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:os-availability-zone:detail", policy.Target{}) {
		return
	}
	writeFault(w, http.StatusForbidden, "forbidden",
		"Policy doesn't allow os_compute_api:os-availability-zone:detail to be performed.")
}
