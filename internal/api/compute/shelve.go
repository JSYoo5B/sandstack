package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

func (h handler) shelveServer(w http.ResponseWriter, r *http.Request, scope requestScope, action string) {
	serverID := pathParam(r, "serverID")
	var err error
	switch action {
	case "shelve":
		err = h.servers.Shelve(scope.actionRequest(), serverID)
	case "shelveOffload":
		err = h.service.ShelveOffload(scope.actionRequest(), serverID)
	default:
		err = h.servers.Unshelve(scope.actionRequest(), serverID)
	}

	var stateErr *appcompute.InvalidStateError
	var lockedErr *appcompute.LockedError
	switch {
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "The server could not be found.")
	case errors.Is(err, appcompute.ErrShelveOffloadForbidden):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.As(err, &lockedErr), errors.As(err, &stateErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to change the server's shelved state.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusAccepted)
	}
}
