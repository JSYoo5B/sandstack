package volume

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func parseExtendVolume(data []byte) (int, error) {
	value, ok := decodeJSONValue(data)
	if !ok {
		return 0, errors.New(malformedRequestBody)
	}
	if fault := extendSchema.check(schemaNode{}.child("os-extend", value)); fault != nil {
		return 0, errors.New(fault.String())
	}
	number, _ := cinderInteger(value.fields["new_size"])
	return int(number.Int64()), nil
}

func (h handler) extendVolume(
	w http.ResponseWriter, r *http.Request, version Version, projectID, volumeID string, data json.RawMessage,
) {
	newSize, err := parseExtendVolume(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, h.extendPolicy(version, projectID, volumeID)) {
		return
	}
	requestID := w.Header().Get("X-Openstack-Request-Id")
	if version.AtLeast(3, 42) {
		err = h.service.StartInUseExtension(projectID, volumeID, newSize, requestID)
	} else {
		err = h.service.StartExtension(projectID, volumeID, newSize, requestID)
	}
	var sizeErr app.ExtensionSizeError
	var stateErr app.ExtensionStateError
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.As(err, &sizeErr):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Invalid input received: New size for extend must be greater than current size. (current: "+
				strconv.Itoa(sizeErr.Current)+", extended: "+strconv.Itoa(sizeErr.Requested)+").")
	case errors.As(err, &stateErr):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Invalid volume: Volume "+volumeID+" status must be '{'status': 'available'}' to extend, currently "+
				string(stateErr.State)+".")
	case writeTypeSizeFault(w, err):
	case writeQuotaFault(w, err):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to extend the volume.")
	default:
		writeEmptyJSON(w, http.StatusAccepted)
	}
}

func (h handler) extendPolicy(version Version, projectID, volumeID string) string {
	volume, err := h.service.Lookup(projectID, volumeID)
	if err == nil && version.AtLeast(3, 42) && volume.State == domain.StateInUse {
		return volumeExtendAttachedPolicy
	}
	return volumeExtendPolicy
}
