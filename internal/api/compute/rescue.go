package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
)

func (h handler) rescueServer(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	body, ok := readActionBody(w, data, rescueSchema())
	if !ok {
		return
	}
	var spec appcompute.ServerRescue
	request := body.fields["rescue"]
	if value, ok := request.field("adminPass"); ok {
		spec.AdminPass = &value.text
	}
	spec.ImageID = request.fields["rescue_image_ref"].text

	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-rescue")
	if !allowed {
		return
	}
	spec.AllowVolumeBacked = scope.version.atLeast(87)
	password, err := h.servers.Rescue(scope.actionRequest(), pathParam(r, "serverID"), spec)
	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	var rescueErr *appcompute.RescueError
	var volumeErr *appcompute.RescueVolumeError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, new(*appcompute.UnqualifiedStateError)):
		writeFault(w, http.StatusConflict, "conflictingRequest",
			invalidStateFault(pathParam(r, "serverID"), "rescue"))
	case errors.As(err, &lockedErr), errors.As(err, &stateErr), errors.As(err, &volumeErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.Is(err, appvolume.ErrVolumeNotFound):
		writeUnexpectedFault(w, "nova.exception.VolumeNotFound")
	case writeGuestRefusal(w, err):
	case errors.Is(err, appcompute.ErrImageMetadata):
		writeUnexpectedFault(w, "ValueError")
	case errors.Is(err, appcompute.ErrCPUSetExpression):
		writeUnexpectedFault(w, "nova.exception.Invalid")
	case errors.As(err, &rescueErr):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to rescue the server.")
	default:
		writeJSON(w, http.StatusOK, struct {
			AdminPass string `json:"adminPass"`
		}{AdminPass: password})
	}
}

func (h handler) unrescueServer(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-unrescue")
	if !allowed {
		return
	}
	err := h.service.Unrescue(scope.actionRequest(), pathParam(r, "serverID"))
	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.As(err, &lockedErr), errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to unrescue the server.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeEmpty(w, http.StatusAccepted)
	}
}
