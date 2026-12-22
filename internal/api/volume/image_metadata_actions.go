package volume

import (
	"encoding/json"
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	setImageMetadataAction   = "os-set_image_metadata"
	unsetImageMetadataAction = "os-unset_image_metadata"

	imageMetadataShowPolicy   = "volume_extension:volume_image_metadata:show"
	imageMetadataSetPolicy    = "volume_extension:volume_image_metadata:set"
	imageMetadataRemovePolicy = "volume_extension:volume_image_metadata:remove"

	maxImageMetadataBytes = 65535
)

var (
	imageMetadataKeyPattern = schemaPattern{
		text:    metadataKeyPattern.text,
		pattern: metadataKeyPattern.pattern,
		schema: schemaOf(typeIs("string"), formatIs("mysql_text",
			func(node schemaNode) (bool, *schemaFault) {
				return len(node.value.text) <= maxImageMetadataBytes, nil
			})),
	}
	setImageMetadataSchema = actionSchema(setImageMetadataAction, closedObject([]schemaProperty{
		property("metadata", schemaOf(typeIs("object"), patternProperties(imageMetadataKeyPattern),
			noAdditionalProperties(nil, imageMetadataKeyPattern))),
	}, required("metadata")))
	unsetImageMetadataSchema = actionSchema(unsetImageMetadataAction, closedObject([]schemaProperty{
		property("key", schemaOf(typeIs("string"), minLength(1), maxLength(maxVolumeTextLength))),
	}, required("key")))
)

func (h handler) setImageMetadata(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, data []byte, body json.RawMessage,
) {
	if !checkRequestSchema(w, data, setImageMetadataSchema) {
		return
	}
	var params struct {
		Metadata map[string]string `json:"metadata"`
	}
	_ = json.Unmarshal(body, &params)
	projectID = h.adminOwnerProject(r, projectID, volumeID, h.service.VolumeProject)
	if !h.guardVolume(w, r, projectID, volumeID,
		imageMetadataSetPolicy, volumeGetPolicy, volumeMetadataUpdatePolicy) {
		return
	}
	metadata, err := h.service.SetImageMetadata(projectID, volumeID, params.Metadata)
	if errors.Is(err, app.ErrVolumeStateConflict) {
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
		return
	}
	writeVolumeMetadata(w, volumeID, metadata, err)
}

func (h handler) unsetImageMetadata(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, data []byte, body json.RawMessage,
) {
	if !checkRequestSchema(w, data, unsetImageMetadataSchema) {
		return
	}
	var params struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(body, &params)
	projectID = h.adminOwnerProject(r, projectID, volumeID, h.service.VolumeProject)
	if !h.guardVolume(w, r, projectID, volumeID,
		imageMetadataRemovePolicy, volumeGetPolicy, volumeMetadataGetPolicy) {
		return
	}
	current, err := h.service.GetImageMetadata(projectID, volumeID)
	if err == nil {
		if _, found := current[params.Key]; !found {
			err = app.ErrVolumeImageMetadataNotFound
		} else if !h.guardVolume(w, r, projectID, volumeID, volumeMetadataDeletePolicy) {
			return
		} else {
			err = h.service.DeleteImageMetadataKey(projectID, volumeID, params.Key)
		}
	}
	switch {
	case err == nil:
		writeEmptyBody(w, http.StatusOK)
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.Is(err, app.ErrVolumeImageMetadataNotFound):
		writeImageMetadataNotFound(w, volumeID)
	case errors.Is(err, app.ErrVolumeStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}
