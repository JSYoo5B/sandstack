package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

const (
	// WebOb writes two spaces between the sentences.
	//
	// https://github.com/Pylons/webob/blob/c0d70f985ff6f04dcc59822ca5216cfd0ada666c/src/webob/exc.py#L907-L909
	removedActionFault = "This resource is no longer available.  No forwarding address is given."
	missingHostFault   = "Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ " +
		"and attach the Nova API log if possible.\n<class 'nova.exception.NovaException'>"
	portDeallocationFault = "Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ " +
		"and attach the Nova API log if possible.\n<class 'neutronclient.common.exceptions.Conflict'>"
)

var resetStateSchema = envelopeSchema("os-resetState", schema{
	typeRule("object"),
	propertiesRule(property{"state", schema{
		typeRule("string"),
		enumRule(
			pyValue{kind: pyString, text: "active"},
			pyValue{kind: pyString, text: "error"},
		),
	}}),
	requiredRule("state"),
	closedRule("state"),
})

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/admin_actions.py#L77-L101
func (h handler) resetServerState(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	body, err := decodePython(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	if !validateNovaBody(w, body, resetStateSchema) {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-admin-actions:reset_state")
	if !allowed {
		return
	}
	target := domaincompute.StatusActive
	if body.fields["os-resetState"].fields["state"].text == "error" {
		target = domaincompute.StatusError
	}
	writeAdminActionResult(w, r, h.servers.ResetState(scope.actionRequest(), pathParam(r, "serverID"), target))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/admin_actions.py#L59-L75
func (h handler) injectNetworkInfo(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-admin-actions:inject_network_info")
	if !allowed {
		return
	}
	writeAdminActionResult(w, r, h.service.InjectNetworkInfo(scope.actionRequest(), pathParam(r, "serverID")))
}

func writeAdminActionResult(w http.ResponseWriter, r *http.Request, err error) {
	var lockedErr *appcompute.LockedError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &lockedErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appcompute.ErrServerWithoutHost):
		writeFault(w, http.StatusInternalServerError, "computeFault", missingHostFault)
	case errors.Is(err, appcompute.ErrPortDeallocation):
		writeFault(w, http.StatusInternalServerError, "computeFault", portDeallocationFault)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to run the server action.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeEmpty(w, http.StatusAccepted)
	}
}
