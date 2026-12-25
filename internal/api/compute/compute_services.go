package compute

import (
	"net/http"
	"strings"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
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
	query := webob.Query(r.URL.RawQuery)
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
		DisabledReason: service.DisabledReason,
	}
	if version.atLeast(serviceUUIDMicroversion) {
		body.ID = service.UUID
	}
	if service.Disabled {
		body.Status = "disabled"
	}
	if !service.Up() {
		body.State = "down"
	}
	if version.atLeast(serviceForcedDownMicroversion) {
		body.ForcedDown = &service.ForcedDown
	}
	return body
}

func lastValue(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/services.py#L19-L68
func computeServiceUpdateSchema(version microversion) schema {
	reason := schema{typeRule("string"), minLengthRule(1), maxLengthRule(255)}
	forcedDown := schema{typeRule("boolean", "string"), enumRule(pythonBooleans()...)}
	if version.atLeast(serviceUUIDMicroversion) {
		return schema{
			typeRule("object"),
			propertiesRule(
				property{"status", schema{typeRule("string"), enumRule(
					pyValue{kind: pyString, text: "enabled"}, pyValue{kind: pyString, text: "disabled"},
				)}},
				property{"disabled_reason", reason},
				property{"forced_down", forcedDown},
			),
			closedRule("status", "disabled_reason", "forced_down"),
		}
	}
	properties := []property{
		{"host", fqdnParameter},
		{"binary", schema{typeRule("string"), minLengthRule(1), maxLengthRule(255)}},
		{"disabled_reason", reason},
	}
	names := []string{"host", "binary", "disabled_reason"}
	if version.atLeast(serviceForcedDownMicroversion) {
		properties = append(properties, property{"forced_down", forcedDown})
		names = append(names, "forced_down")
	}
	return schema{
		typeRule("object"),
		propertiesRule(properties...),
		requiredRule("host", "binary"),
		closedRule(names...),
	}
}

type computeServiceStatusBody struct {
	Host           string  `json:"host"`
	Binary         string  `json:"binary"`
	Status         string  `json:"status"`
	DisabledReason *string `json:"disabled_reason,omitempty"`
}

type computeServiceForcedDownBody struct {
	Host       string `json:"host"`
	Binary     string `json:"binary"`
	ForcedDown bool   `json:"forced_down"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L392-L425
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L133-L221
func (h handler) updateComputeService(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "service")
	if !ok || !validateNovaBody(w, body, computeServiceUpdateSchema(scope.version)) {
		return
	}
	id := pathParam(r, "serviceID")
	if scope.version.atLeast(serviceUUIDMicroversion) {
		h.updateComputeServiceByUUID(w, scope, id, body)
		return
	}
	if !h.authorize(w, scope, "os_compute_api:os-services:update", policy.Target{}) {
		return
	}
	host, binary := body.fields["host"].text, body.fields["binary"].text
	var update appcompute.ComputeServiceUpdate
	var response any
	switch {
	case id == "enable":
		update.Disabled = new(bool)
		response = computeServiceStatusBody{Host: host, Binary: binary, Status: "enabled"}
	case id == "disable" || id == "disable-log-reason":
		disabled := true
		update.Disabled = &disabled
		if id == "disable-log-reason" {
			reason, ok := body.field("disabled_reason")
			if !ok {
				writeFault(w, http.StatusBadRequest, "badRequest", "Missing disabled reason field")
				return
			}
			update.DisabledReason = &reason.text
		}
		response = computeServiceStatusBody{
			Host: host, Binary: binary, Status: "disabled", DisabledReason: update.DisabledReason,
		}
	case id == "force-down" && scope.version.atLeast(serviceForcedDownMicroversion):
		value, ok := body.field("forced_down")
		if !ok {
			writeFault(w, http.StatusBadRequest, "badRequest", "Missing forced_down field")
			return
		}
		forcedDown := pythonTruth(value)
		update.ForcedDown = &forcedDown
		response = computeServiceForcedDownBody{Host: host, Binary: binary, ForcedDown: forcedDown}
	default:
		writeFault(w, http.StatusNotFound, "itemNotFound", "Unknown action")
		return
	}
	if !refuseServiceBinary(w, binary) {
		return
	}
	if _, err := h.service.FindComputeService(host, binary); err != nil {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Host '"+host+"' is not mapped to any cell")
		return
	}
	h.service.UpdateComputeHostService(update)
	writeJSON(w, http.StatusOK, map[string]any{"service": response})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/services.py#L427-L504
func (h handler) updateComputeServiceByUUID(w http.ResponseWriter, scope requestScope, id string, body pyValue) {
	if !isUUIDLike(id) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid uuid "+id)
		return
	}
	if !h.authorize(w, scope, "os_compute_api:os-services:update", policy.Target{}) {
		return
	}
	service, err := h.service.GetComputeService(id)
	if err != nil {
		writeFault(w, http.StatusNotFound, "itemNotFound", "Service "+id+" could not be found.")
		return
	}
	if !refuseServiceBinary(w, service.Binary) {
		return
	}
	var update appcompute.ComputeServiceUpdate
	reason, hasReason := body.field("disabled_reason")
	if status, ok := body.field("status"); ok {
		disabled := status.text == "disabled"
		update.Disabled = &disabled
		switch {
		case !disabled && hasReason:
			writeFault(w, http.StatusBadRequest, "badRequest",
				"Specifying 'disabled_reason' with status 'enabled' is invalid.")
			return
		case disabled && hasReason:
			update.DisabledReason = &reason.text
		}
	}
	if value, ok := body.field("forced_down"); ok {
		forcedDown := pythonTruth(value)
		update.ForcedDown = &forcedDown
	}
	if update.Disabled == nil && update.ForcedDown == nil {
		writeFault(w, http.StatusBadRequest, "badRequest",
			"No updates were requested. Fields 'status' or 'forced_down' should be specified.")
		return
	}
	service = h.service.UpdateComputeHostService(update)
	writeJSON(w, http.StatusOK, map[string]computeServiceBody{"service": computeServiceView(service, scope.version)})
}

func refuseServiceBinary(w http.ResponseWriter, binary string) bool {
	if binary == appcompute.ComputeBinary {
		return true
	}
	writeFault(w, http.StatusBadRequest, "badRequest", "Updating a "+binary+
		" service is not supported. Only nova-compute services can be updated.")
	return false
}

// https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/strutils.py#L187-L224
func pythonTruth(value pyValue) bool {
	if value.kind == pyBool {
		return value.flag
	}
	switch strings.ToLower(value.text) {
	case "1", "t", "true", "on", "y", "yes":
		return true
	}
	return false
}
