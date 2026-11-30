package volume

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	readOnlyAction = "os-update_readonly_flag"
	readOnlyField  = "readonly"
)

var (
	visibleAdminMetadataKeys = []string{"readonly", "attached_mode"}
	cinderBooleanEnum        = "[True, 'True', 'TRUE', 'true', '1', 'ON', 'On', 'on', 'YES', 'Yes', 'yes', 'y', 't', " +
		"False, 'False', 'FALSE', 'false', '0', 'OFF', 'Off', 'off', 'NO', 'No', 'no', 'n', 'f']"
)

func (h handler) updateVolumeReadOnly(w http.ResponseWriter, projectID, volumeID string, data json.RawMessage) {
	readOnly, message := parseReadOnly(data)
	if message != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", message)
		return
	}
	err := h.service.SetReadOnly(projectID, volumeID, readOnly)
	var stateErr app.ReadOnlyStateError
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume "+volumeID+" could not be found.")
	case errors.As(err, &stateErr):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+stateErr.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to update the volume readonly flag.")
	default:
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusAccepted)
	}
}

func parseReadOnly(data json.RawMessage) (bool, string) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return false, invalidReadOnlyInput(readOnlyAction, data, pythonRepr(data)+" is not of type 'object'")
	}
	if raw, ok := fields[readOnlyField]; ok {
		if readOnly, valid := parseCinderBoolean(raw); valid {
			return readOnly, unexpectedReadOnlyFields(data, fields)
		}
		if !isJSONBooleanOrString(raw) {
			return false, invalidReadOnlyInput(readOnlyField, raw, pythonRepr(raw)+" is not of type 'boolean', 'string'")
		}
		return false, invalidReadOnlyInput(readOnlyField, raw, pythonRepr(raw)+" is not one of "+cinderBooleanEnum)
	}
	return false, invalidReadOnlyInput(readOnlyAction, data, "'"+readOnlyField+"' is a required property")
}

func unexpectedReadOnlyFields(data json.RawMessage, fields map[string]json.RawMessage) string {
	extras := make([]string, 0, len(fields))
	for key := range fields {
		if key != readOnlyField {
			extras = append(extras, key)
		}
	}
	if len(extras) == 0 {
		return ""
	}
	slices.Sort(extras)
	quoted := make([]string, len(extras))
	for i, key := range extras {
		quoted[i] = pythonString(key)
	}
	verb := "was"
	if len(extras) > 1 {
		verb = "were"
	}
	return invalidReadOnlyInput(readOnlyAction, data,
		"Additional properties are not allowed ("+strings.Join(quoted, ", ")+" "+verb+" unexpected)")
}

func isJSONBooleanOrString(raw json.RawMessage) bool {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	switch value.(type) {
	case bool, string:
		return true
	}
	return false
}

func invalidReadOnlyInput(path string, value json.RawMessage, message string) string {
	return "Invalid input for field/attribute " + path + ". Value: " + pythonText(value) + ". " + message
}

func visibleMetadata(metadata, adminMetadata map[string]string) map[string]string {
	visible := make(map[string]string, len(metadata)+len(adminMetadata))
	maps.Copy(visible, metadata)
	for _, key := range visibleAdminMetadataKeys {
		if value, ok := adminMetadata[key]; ok {
			visible[key] = value
		}
	}
	return visible
}
