package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

const instanceDiagnosticsVersion = 48

var changePasswordSchema = envelopeSchema("changePassword", schema{
	typeRule("object"),
	propertiesRule(property{"adminPass", schema{typeRule("string")}}),
	requiredRule("adminPass"),
	closedRule("adminPass"),
})

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/admin_password.py#L33-L62
func (h handler) changeAdminPassword(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	body, err := decodePython(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	if !validateNovaBody(w, body, changePasswordSchema) {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-admin-password")
	if !allowed {
		return
	}
	serverID := pathParam(r, "serverID")
	err = h.service.ChangeAdminPassword(scope.actionRequest(), serverID)
	var unqualified *appcompute.UnqualifiedStateError
	if errors.As(err, &unqualified) || errors.Is(err, appcompute.ErrServerLocked) {
		writeFault(w, http.StatusConflict, "conflictingRequest",
			"Instance "+serverID+" is in an invalid state for 'changePassword'")
		return
	}
	var stateErr *appcompute.InvalidStateError
	if errors.As(err, &stateErr) {
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
		return
	}
	writeAdminActionResult(w, r, err)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_password.py#L34-L63
func (h handler) showServerPassword(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.guardServerPassword(w, r, scope, "os_compute_api:os-server-password:show") {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"password": ""})
}

func (h handler) clearServerPassword(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if !h.guardServerPassword(w, r, scope, "os_compute_api:os-server-password:clear") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeEmpty(w, http.StatusNoContent)
}

func (h handler) guardServerPassword(
	w http.ResponseWriter, r *http.Request, scope requestScope, rule string,
) bool {
	scope, allowed := h.authorizeServer(w, r, scope, rule)
	if !allowed {
		return false
	}
	if err := h.service.CheckServer(scope.projectID, pathParam(r, "serverID")); err != nil {
		writeServerNotFound(w, r)
		return false
	}
	return true
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_diagnostics.py#L40-L63
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/virt/fake.py#L409-L450
func (h handler) showServerDiagnostics(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-server-diagnostics")
	if !allowed {
		return
	}
	err := h.service.CheckDiagnostics(scope.projectID, pathParam(r, "serverID"))
	var notReady *appcompute.NotReadyError
	var stateErr *appcompute.InvalidStateError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &notReady), errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to read the server diagnostics.")
	case scope.version.atLeast(instanceDiagnosticsVersion):
		writeJSON(w, http.StatusOK, fakeInstanceDiagnostics())
	default:
		writeJSON(w, http.StatusOK, fakeDiagnostics())
	}
}

func fakeDiagnostics() map[string]int64 {
	return map[string]int64{
		"cpu0_time": 17300000000, "memory": 524288,
		"vda_errors": -1, "vda_read": 262144, "vda_read_req": 112, "vda_write": 5778432, "vda_write_req": 488,
		"vnet1_rx": 2070139, "vnet1_rx_drop": 0, "vnet1_rx_errors": 0, "vnet1_rx_packets": 26701,
		"vnet1_tx": 140208, "vnet1_tx_drop": 0, "vnet1_tx_errors": 0, "vnet1_tx_packets": 662,
	}
}

func fakeInstanceDiagnostics() map[string]any {
	return map[string]any{
		"state": "running", "driver": "libvirt", "hypervisor": "kvm", "hypervisor_os": "ubuntu",
		"uptime": 46664, "config_drive": true, "num_cpus": 1, "num_nics": 1, "num_disks": 1,
		"cpu_details": []map[string]int64{{"id": 0, "time": 17300000000, "utilisation": 15}},
		"nic_details": []map[string]any{{
			"mac_address": "01:23:45:67:89:ab",
			"rx_octets":   2070139, "rx_errors": 100, "rx_drop": 200, "rx_packets": 26701, "rx_rate": 300,
			"tx_octets": 140208, "tx_errors": 400, "tx_drop": 500, "tx_packets": 662, "tx_rate": 600,
		}},
		"disk_details": []map[string]int64{{
			"read_bytes": 262144, "read_requests": 112, "write_bytes": 5778432, "write_requests": 488,
			"errors_count": 1,
		}},
		"memory_details": map[string]int64{"maximum": 524288, "used": 0},
	}
}
