package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
)

// writeGuestRefusal answers an action that the server's guest settings rule
// out, and settings that the action's handler does not expect.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L788-L814
func writeGuestRefusal(w http.ResponseWriter, err error) bool {
	switch {
	case errors.As(err, new(*appcompute.UnsupportedOperationError)):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, appcompute.ErrImageNameMissing):
		writeUnexpectedFault(w, "NotImplementedError")
	case errors.Is(err, appcompute.ErrGuestSetting):
		writeUnexpectedFault(w, "nova.exception.Invalid")
	default:
		return false
	}
	return true
}
