package compute

import (
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const (
	serviceForcedDownMicroversion = 11
	serviceUUIDMicroversion       = 53
)

type computeServiceBody struct {
	Binary         string  `json:"binary"`
	Host           string  `json:"host"`
	ID             any     `json:"id"`
	Zone           string  `json:"zone"`
	Status         string  `json:"status"`
	State          string  `json:"state"`
	UpdatedAt      string  `json:"updated_at"`
	DisabledReason *string `json:"disabled_reason"`
	ForcedDown     *bool   `json:"forced_down,omitempty"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L54-L125
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L371-L390
func (h handler) listComputeServices(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.authorize(w, scope, "os_compute_api:os-services:list", policy.Target{}) {
		return
	}
	query := r.URL.Query()
	host, binary := lastValue(query["host"]), lastValue(query["binary"])
	bodies := []computeServiceBody{}
	for _, service := range h.service.ListComputeServices() {
		if (host != "" && service.Host != host) || (binary != "" && service.Binary != binary) {
			continue
		}
		bodies = append(bodies, computeServiceView(service, scope.version))
	}
	writeJSON(w, http.StatusOK, map[string][]computeServiceBody{"services": bodies})
}

func computeServiceView(service appcompute.ComputeService, version microversion) computeServiceBody {
	body := computeServiceBody{
		Binary: service.Binary, Host: service.Host, ID: service.ID, Zone: service.Zone,
		Status: "enabled", State: "up", UpdatedAt: service.UpdatedAt.Format(actionTimeLayout),
	}
	if version.atLeast(serviceUUIDMicroversion) {
		body.ID = service.UUID
	}
	if version.atLeast(serviceForcedDownMicroversion) {
		body.ForcedDown = new(bool)
	}
	return body
}

func lastValue(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}
