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
	err = h.service.Retype(projectID, volumeID, newType, onDemand, h.isAdmin(r), func() error {
		return h.authorizeAll(r, projectID, volumeMultiattachPolicy)
	})
	var multiattachErr app.MultiattachRetypeError
	var refusal app.PolicyError
	var hiddenType app.HiddenVolumeTypeError
	switch {
	case errors.As(err, &hiddenType):
		writeVolumeTypeIDNotFound(w, hiddenType.ID)
	case errors.Is(err, app.ErrRetypeQuotaUsage):
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	case errors.As(err, &refusal):
		writePolicyRefusal(w, refusal.Action)
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.Is(err, app.ErrVolumeTypeNotFound):
		writeVolumeTypeNotFound(w, newType)
	case errors.Is(err, app.ErrRetypeConflict), errors.Is(err, app.ErrRetypeEncryptedMultiattach),
		errors.As(err, &multiattachErr):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case writeTypeSizeFault(w, err):
	case writeQuotaFault(w, err):
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to retype the volume.")
	default:
		writeEmptyJSON(w, http.StatusAccepted)
	}
}

func writeTypeSizeFault(w http.ResponseWriter, err error) bool {
	var sizeErr app.TypeSizeError
	if !errors.As(err, &sizeErr) {
		return false
	}
	writeFault(w, http.StatusBadRequest, "badRequest", sizeErr.Error())
	return true
}
