package volume

import (
	"encoding/json"
	"errors"
	"net/http"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

func (h handler) updateVolume(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readJSONBody(w, r, "volume")
	if !ok {
		return
	}
	schema := volumeUpdateSchema
	if volumeVersion(r).AtLeast(3, 53) {
		schema = volumeUpdateV353Schema
	}
	if !checkRequestSchema(w, data, schema) {
		return
	}
	changes, err := parseUpdateVolume(data)
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}

	if !h.guardVolume(w, r, projectID, pathParam(r, "volumeID"), volumeGetPolicy, volumeUpdatePolicy) {
		return
	}
	volume, previousUpdatedAt, err := h.service.Update(projectID, pathParam(r, "volumeID"), changes)
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, pathParam(r, "volumeID"))
	case errors.Is(err, app.ErrVolumeInMaintenance):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to update the volume.")
	default:
		// Cinder renders the update response without reloading the database timestamp.
		volume.UpdatedAt = previousUpdatedAt
		writeJSON(w, http.StatusOK, volumeResponse{Volume: h.describeVolume(r, volume)})
	}
}

func parseUpdateVolume(data []byte) (app.VolumeUpdate, error) {
	if !utf8.Valid(data) {
		return app.VolumeUpdate{}, errInvalidVolumeObject
	}
	envelope, err := readLastValueObject(data)
	if err != nil || len(envelope) != 1 {
		return app.VolumeUpdate{}, errInvalidVolumeObject
	}
	fields, err := readLastValueObject(envelope["volume"])
	if err != nil {
		return app.VolumeUpdate{}, errInvalidVolumeObject
	}
	var changes app.VolumeUpdate
	for field, value := range fields {
		if field == "metadata" {
			changes.Metadata, err = parseMetadataValues(value, cinderMetadataKey)
			if err != nil {
				return app.VolumeUpdate{}, err
			}
			continue
		}
		text, err := decodeNullableText(value)
		if err != nil {
			return app.VolumeUpdate{}, errInvalidVolumeObject
		}
		text.Value = pythontext.TrimSpace(text.Value)
		switch field {
		case "name":
			changes.Name = text
		case "description":
			changes.Description = text
		case "display_name":
			if fields["name"] == nil {
				changes.Name = text
			}
		case "display_description":
			if fields["description"] == nil {
				changes.Description = text
			}
		default:
			return app.VolumeUpdate{}, errInvalidVolumeObject
		}
	}
	return changes, nil
}

func decodeNullableText(data json.RawMessage) (*domain.NullableText, error) {
	var value *string
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, err
	}
	if value == nil {
		return &domain.NullableText{}, nil
	}
	return &domain.NullableText{Value: *value, Valid: true}, nil
}
