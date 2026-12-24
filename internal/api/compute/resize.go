package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

const diskConfigField = "OS-DCF:diskConfig"

func (h handler) resizeServer(w http.ResponseWriter, r *http.Request, scope requestScope, data []byte) {
	body, ok := readActionBody(w, data, resizeSchema())
	if !ok {
		return
	}
	request := body.fields["resize"]
	flavorID := request.fields["flavorRef"].str()
	autoDiskConfig := autoDiskConfigOf(request)

	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:servers:resize")
	if !allowed {
		return
	}
	err := h.servers.Resize(scope.actionRequest(), pathParam(r, "serverID"), flavorID, autoDiskConfig)
	if errors.As(err, new(*appcompute.UnqualifiedStateError)) {
		writeFault(w, http.StatusConflict, "conflictingRequest", invalidStateFault(pathParam(r, "serverID"), "resize"))
		return
	}
	if errors.As(err, new(*appcompute.NotReadyError)) {
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
		return
	}
	writeResizeResult(w, r, err, http.StatusAccepted)
}

func (h handler) finishServerResize(w http.ResponseWriter, r *http.Request, scope requestScope, revert bool) {
	rule := "os_compute_api:servers:confirm_resize"
	if revert {
		rule = "os_compute_api:servers:revert_resize"
	}
	scope, allowed := h.authorizeServer(w, r, scope, rule)
	if !allowed {
		return
	}
	serverID := pathParam(r, "serverID")
	if revert {
		writeResizeResult(w, r, h.service.RevertResize(scope.actionRequest(), serverID), http.StatusAccepted)
		return
	}
	writeResizeResult(w, r, h.service.ConfirmResize(scope.actionRequest(), serverID), http.StatusNoContent)
}

func writeResizeResult(w http.ResponseWriter, r *http.Request, err error, success int) {
	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	var quotaErr *appcompute.RevertQuotaError
	switch {
	case errors.As(err, &quotaErr):
		writeUnexpectedFault(w, quotaErr.Class)
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appcompute.ErrInvalidResize), errors.Is(err, appcompute.ErrNotResized):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, appcompute.ErrImageConfigDrive), errors.Is(err, appcompute.ErrCPUSetExpression):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid instance image.")
	case errors.Is(err, appcompute.ErrExtraSpecNumber):
		writeUnexpectedFault(w, "ValueError")
	case errors.Is(err, appcompute.ErrImageNameMissing):
		writeUnexpectedFault(w, "NotImplementedError")
	case errors.Is(err, appcompute.ErrQuotaExceeded), errors.Is(err, appcompute.ErrZeroDiskFlavor):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.As(err, new(*appcompute.CreateError)):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.As(err, &lockedErr), errors.As(err, &stateErr), errors.Is(err, appcompute.ErrServiceUnavailable):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to resize the server.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		writeEmpty(w, success)
	}
}

func autoDiskConfigOf(request pyValue) *bool {
	value, ok := request.field(diskConfigField)
	if !ok {
		return nil
	}
	auto := value.text == "AUTO"
	return &auto
}
