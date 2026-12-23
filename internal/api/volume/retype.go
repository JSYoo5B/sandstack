package volume

import (
	"encoding/json"
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

var errInvalidRetypeAction = errors.New(
	"expected os-retype with a string new_type and an optional migration_policy of never or on-demand",
)

func parseRetype(data json.RawMessage) (string, bool, error) {
	fields, err := readLastValueObject(data)
	if err != nil {
		return "", false, errInvalidRetypeAction
	}
	var newType *string
	if json.Unmarshal(fields["new_type"], &newType) != nil || newType == nil {
		return "", false, errInvalidRetypeAction
	}
	onDemand := false
	for field, raw := range fields {
		switch field {
		case "new_type":
		case "migration_policy":
			var policy *string
			if json.Unmarshal(raw, &policy) != nil || policy == nil ||
				(*policy != "never" && *policy != "on-demand") {
				return "", false, errInvalidRetypeAction
			}
			onDemand = *policy == "on-demand"
		default:
			return "", false, errInvalidRetypeAction
		}
	}
	return *newType, onDemand, nil
}

func (h handler) retypeVolume(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, data json.RawMessage,
) {
	newType, onDemand, err := parseRetype(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeRetypePolicy) {
		return
	}
	err = h.service.Retype(projectID, volumeID, newType, onDemand)
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.Is(err, app.ErrVolumeTypeNotFound):
		writeVolumeTypeNotFound(w, newType)
	case errors.Is(err, app.ErrVolumeStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest", "Retype requires the available or in-use state.")
	case errors.Is(err, app.ErrRetypeGroupedVolume):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, app.ErrVolumeTypeUnchanged):
		writeFault(w, http.StatusBadRequest, "badRequest", "The requested type must differ from the volume type.")
	case writeQuotaFault(w, err):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to retype the volume.")
	default:
		writeEmptyJSON(w, http.StatusAccepted)
	}
}
