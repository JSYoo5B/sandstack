package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appimage "github.com/JSYoo5B/sandstack/internal/app/image"
)

// writeImageCreateBadRequest answers a Glance 400 for createImage, the only
// action whose handler catches it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L1466-L1474
func writeImageCreateBadRequest(w http.ResponseWriter, err error) bool {
	if !imageCreateInvalid(err) {
		return false
	}
	writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	return true
}

// writeImageCreateFault answers a Glance refusal that the action's handler does
// not catch. Nova translates a Glance 400 and leaves a 413 as it is.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L765-L814
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L1008-L1016
func writeImageCreateFault(w http.ResponseWriter, err error) bool {
	class := "<class 'nova.exception.Invalid'>"
	switch {
	case errors.As(err, new(*appimage.PropertyQuotaError)):
		class = "<class 'glanceclient.exc.HTTPOverLimit'>"
	case !imageCreateInvalid(err):
		return false
	}
	writeFault(w, http.StatusInternalServerError, "computeFault", unexpectedFaultPrefix+class)
	return true
}

func imageCreateInvalid(err error) bool {
	return errors.As(err, new(*appimage.EncryptionError)) || errors.As(err, new(*appimage.StoredValueError))
}

// writeImageFieldFault reports a property that Nova's image client or Glance
// refuses because it is named like an image field.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L765-L817
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L1008-L1016
func writeImageFieldFault(w http.ResponseWriter, err error) bool {
	var refused *appcompute.ImageRefusedError
	switch {
	case errors.As(err, &refused):
		writeFault(w, http.StatusForbidden, "forbidden", refused.Message)
	case errors.As(err, new(*appcompute.ImageActivationError)):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, appcompute.ErrImageFieldType):
		writeUnexpectedFault(w, "TypeError")
	case errors.As(err, new(*appimage.ImageExistsError)):
		writeUnexpectedFault(w, "glanceclient.exc.HTTPConflict")
	default:
		return false
	}
	return true
}
