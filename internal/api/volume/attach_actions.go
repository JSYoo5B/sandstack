package volume

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	attachAction    = "os-attach"
	detachAction    = "os-detach"
	attachNameLimit = 255
)

var attachModes = []string{app.AttachModeReadWrite, app.AttachModeReadOnly}

func (h handler) reserveVolume(w http.ResponseWriter, r *http.Request, projectID, volumeID string) {
	if h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeReservePolicy) {
		h.writeAttachResult(w, volumeID, h.service.Reserve(projectID, volumeID))
	}
}

func (h handler) unreserveVolume(w http.ResponseWriter, r *http.Request, projectID, volumeID string) {
	if h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeUnreservePolicy) {
		h.writeAttachResult(w, volumeID, h.service.Unreserve(projectID, volumeID))
	}
}

func (h handler) beginVolumeDetaching(w http.ResponseWriter, r *http.Request, projectID, volumeID string) {
	if h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeBeginDetachingPolicy) {
		h.writeAttachResult(w, volumeID, h.service.BeginDetaching(projectID, volumeID))
	}
}

func (h handler) rollVolumeDetaching(w http.ResponseWriter, r *http.Request, projectID, volumeID string) {
	if h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeRollDetachingPolicy) {
		h.writeAttachResult(w, volumeID, h.service.RollDetaching(projectID, volumeID))
	}
}

func (h handler) attachVolume(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, data json.RawMessage,
) {
	request, message := parseAttachRequest(data)
	if message != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", message)
		return
	}
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeAttachPolicy) {
		return
	}
	_, err := h.service.LegacyAttach(projectID, volumeID, request)
	h.writeAttachResult(w, volumeID, err)
}

func (h handler) detachVolume(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, data json.RawMessage,
) {
	attachmentID, message := parseDetachRequest(data)
	if message != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", message)
		return
	}
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeDetachPolicy) {
		return
	}
	h.writeAttachResult(w, volumeID, h.service.LegacyDetach(projectID, volumeID, attachmentID, requestSource(r)))
}

func (h handler) writeAttachResult(w http.ResponseWriter, volumeID string, err error) {
	var modeErr app.AttachModeError
	var computeErr app.ComputeAttachmentError
	var ambiguous app.AmbiguousDetachError
	switch {
	case err == nil:
		writeEmptyJSON(w, http.StatusAccepted)
	case errors.Is(err, app.ErrVolumeNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume "+volumeID+" could not be found.")
	case errors.As(err, &modeErr):
		writeFault(w, http.StatusBadRequest, "badRequest", modeErr.Error())
	case errors.As(err, &computeErr):
		writeFault(w, http.StatusConflict, "conflictingRequest", "ConflictNovaUsingAttachment: "+computeErr.Error())
	case errors.As(err, &ambiguous):
		writeFault(w, http.StatusBadRequest, "badRequest", ambiguous.Error())
	case errors.Is(err, app.ErrMismatchedAttachment):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: "+err.Error())
	case errors.Is(err, app.ErrVolumeStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to change the volume attachment.")
	}
}

func parseAttachRequest(data json.RawMessage) (app.AttachRequest, string) {
	fields, ok := jsonObject(data)
	if !ok {
		return app.AttachRequest{}, invalidActionInput(attachAction, data, pythonRepr(data)+" is not of type 'object'")
	}
	request := app.AttachRequest{Mode: app.AttachModeReadWrite}
	if raw, present := fields["instance_uuid"]; present {
		value, valid := jsonString(raw)
		if !valid {
			return app.AttachRequest{}, invalidActionInput("instance_uuid", raw, pythonRepr(raw)+" is not of type 'string'")
		}
		if !isUUIDLike(value) {
			return app.AttachRequest{}, invalidActionInput("instance_uuid", raw, pythonRepr(raw)+" is not a 'uuid'")
		}
		request.InstanceUUID = value
	}
	if raw, present := fields["mountpoint"]; present {
		value, message := boundedString("mountpoint", raw, 1)
		if message != "" {
			return app.AttachRequest{}, message
		}
		request.MountPoint = value
	}
	if raw, present := fields["host_name"]; present {
		value, message := boundedString("host_name", raw, 0)
		if message != "" {
			return app.AttachRequest{}, message
		}
		request.HostName = value
	}
	if raw, present := fields["mode"]; present {
		value, valid := jsonString(raw)
		if !valid {
			return app.AttachRequest{}, invalidActionInput("mode", raw, pythonRepr(raw)+" is not of type 'string'")
		}
		if !slices.Contains(attachModes, value) {
			return app.AttachRequest{}, invalidActionInput("mode", raw, pythonRepr(raw)+" is not one of ['rw', 'ro']")
		}
		request.Mode = value
	}
	if _, present := fields["mountpoint"]; !present {
		return app.AttachRequest{}, invalidActionInput(attachAction, data, "'mountpoint' is a required property")
	}
	_, hasInstance := fields["instance_uuid"]
	_, hasHost := fields["host_name"]
	if !hasInstance && !hasHost {
		return app.AttachRequest{}, invalidActionInput(attachAction, data,
			pythonRepr(data)+" is not valid under any of the given schemas")
	}
	if message := unexpectedActionFields(attachAction, data, fields,
		"instance_uuid", "mountpoint", "host_name", "mode"); message != "" {
		return app.AttachRequest{}, message
	}
	return request, ""
}

func parseDetachRequest(data json.RawMessage) (string, string) {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return "", ""
	}
	fields, ok := jsonObject(data)
	if !ok {
		return "", invalidActionInput(detachAction, data, pythonRepr(data)+" is not of type 'object', 'null'")
	}
	attachmentID := ""
	if raw, present := fields["attachment_id"]; present && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		value, valid := jsonString(raw)
		if !valid || !isUUIDLike(value) {
			return "", invalidActionInput("attachment_id", raw,
				pythonRepr(raw)+" is not valid under any of the given schemas")
		}
		attachmentID = value
	}
	return attachmentID, unexpectedActionFields(detachAction, data, fields, "attachment_id")
}

func jsonObject(data json.RawMessage) (map[string]json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return nil, false
	}
	return fields, true
}

func jsonString(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", false
	}
	var value string
	return value, json.Unmarshal(trimmed, &value) == nil
}

func boundedString(field string, raw json.RawMessage, minimum int) (string, string) {
	value, valid := jsonString(raw)
	switch length := utf8.RuneCountInString(value); {
	case !valid:
		return "", invalidActionInput(field, raw, pythonRepr(raw)+" is not of type 'string'")
	case length < minimum:
		return "", invalidActionInput(field, raw, pythonRepr(raw)+" should be non-empty")
	case length > attachNameLimit:
		return "", invalidActionInput(field, raw, pythonRepr(raw)+" is too long")
	}
	return value, ""
}

func isUUIDLike(value string) bool {
	hex := strings.ReplaceAll(strings.ReplaceAll(value, "urn:", ""), "uuid:", "")
	hex = strings.ReplaceAll(strings.Trim(hex, "{}"), "-", "")
	if len(hex) != 32 {
		return false
	}
	for _, r := range hex {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

func unexpectedActionFields(action string, data json.RawMessage, fields map[string]json.RawMessage,
	allowed ...string,
) string {
	extras := make([]string, 0, len(fields))
	for key := range fields {
		if !slices.Contains(allowed, key) {
			extras = append(extras, key)
		}
	}
	if len(extras) == 0 {
		return ""
	}
	return invalidActionInput(action, data, additionalPropertiesMessage(extras))
}

func invalidActionInput(path string, value json.RawMessage, message string) string {
	return "Invalid input for field/attribute " + path + ". Value: " + pythonText(value) + ". " + message
}
