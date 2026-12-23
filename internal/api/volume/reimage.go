package volume

import (
	"encoding/json"
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const reimageAction = "os-reimage"

var reimageSchema = actionSchema(reimageAction, closedObject([]schemaProperty{
	property("image_id", uuidSchema),
	property("reimage_reserved", booleanSchema),
}, required("image_id")))

func (h handler) reimageVolume(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, data json.RawMessage,
) {
	var params struct {
		ImageID         string          `json:"image_id"`
		ReimageReserved json.RawMessage `json:"reimage_reserved"`
	}
	if err := json.Unmarshal(data, &params); err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", malformedRequestBody)
		return
	}
	allowReserved := false
	if params.ReimageReserved != nil {
		allowReserved, _ = parseCinderBoolean(params.ReimageReserved)
	}
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy) {
		return
	}
	err := h.service.StartReimage(projectID, volumeID, app.ReimageRequest{
		ImageID:       params.ImageID,
		AllowReserved: allowReserved,
		Admin:         h.isAdmin(r),
		Authorize: func(reserved bool) error {
			if reserved {
				return h.authorizeAll(r, projectID, volumeReimageReservedPolicy)
			}
			return h.authorizeAll(r, projectID, volumeReimagePolicy)
		},
	})
	var refusal app.PolicyError
	var imageNotFound app.ReimageImageNotFoundError
	var snapshotNotFound app.ImageSnapshotNotFoundError
	var snapshotSize app.ReimageSnapshotSizeError
	var stateErr app.ReimageStateError
	var imageErr app.ReimageImageError
	switch {
	case err == nil:
		writeEmptyJSON(w, http.StatusAccepted)
	case errors.As(err, &refusal):
		writePolicyRefusal(w, refusal.Action)
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.Is(err, app.ErrReimageMultipleAttachments):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.As(err, &imageNotFound), errors.As(err, &snapshotNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", err.Error())
	case errors.As(err, &snapshotSize), errors.As(err, &stateErr), errors.As(err, &imageErr):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}
