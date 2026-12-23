package volume

import (
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

func (h handler) showVolumeMetadata(w http.ResponseWriter, r *http.Request, projectID string) {
	volumeID := pathParam(r, "volumeID")
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeMetadataGetPolicy) {
		return
	}
	metadata, err := h.service.GetVolumeMetadata(projectID, volumeID)
	if err == nil && volumeVersion(r).AtLeast(3, 15) {
		writeMetadataDocument(w, metadata)
		return
	}
	writeVolumeMetadata(w, volumeID, metadata, err)
}

func (h handler) changeVolumeMetadata(
	change func(string, string, map[string]string) (map[string]string, error),
	conditional bool,
	action string,
) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readJSONBody(w, r, "volume metadata")
		if !ok {
			return
		}
		if !checkRequestSchema(w, data, volumeMetadataSchema) {
			return
		}
		values, err := parseMetadataRequest(data, cinderMetadataKey)
		if err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		}
		volumeID := pathParam(r, "volumeID")
		if conditional {
			matched, err := metadataPreconditionHolds(r, func() (map[string]string, error) {
				return h.service.GetVolumeMetadata(projectID, volumeID)
			})
			if err != nil {
				writeVolumeMetadata(w, volumeID, nil, err)
				return
			}
			if !matched {
				writePreconditionFailed(w)
				return
			}
		}
		if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, action) {
			return
		}
		metadata, err := change(projectID, volumeID, values)
		writeVolumeMetadata(w, volumeID, metadata, err)
	}
}

func writeVolumeMetadata(w http.ResponseWriter, volumeID string, values map[string]string, err error) {
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.Is(err, app.ErrVolumeStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to access volume metadata.")
	default:
		writeJSON(w, http.StatusOK, metadataResponse{Metadata: values})
	}
}
