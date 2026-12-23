package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1564-L1584
func (h handler) triggerCrashDump(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	rules := envelopeSchema("trigger_crash_dump", schema{typeRule("null")})
	if _, ok := readActionBody(w, data, rules); !ok {
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:trigger_crash_dump")
	if !allowed {
		return
	}
	err := h.service.TriggerCrashDump(scope.actionRequest(), pathParam(r, "serverID"))
	var notReady *appcompute.NotReadyError
	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, new(*appcompute.UnqualifiedStateError)):
		writeFault(w, http.StatusConflict, "conflictingRequest",
			invalidStateFault(pathParam(r, "serverID"), "trigger_crash_dump"))
	case errors.As(err, &notReady), errors.As(err, &stateErr), errors.As(err, &lockedErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to trigger a crash dump.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeEmpty(w, http.StatusAccepted)
	}
}
