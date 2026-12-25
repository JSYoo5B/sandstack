package volume

import (
	"encoding/json"
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	initializeConnectionAction = "os-initialize_connection"
	terminateConnectionAction  = "os-terminate_connection"
	volumeInitializePolicy     = "volume_extension:volume_actions:initialize_connection"
)

var (
	initializeConnectionSchema = actionSchema(initializeConnectionAction, closedObject([]schemaProperty{
		property("connector", schemaOf(typeIs("object", "string"))),
	}, required("connector")))
	terminateConnectionSchema = actionSchema(terminateConnectionAction, closedObject([]schemaProperty{
		property("connector", schemaOf(typeIs("string", "object", "null"))),
	}, required("connector")))
)

func (h handler) initializeConnection(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, body json.RawMessage,
) {
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeInitializePolicy) {
		return
	}
	var params struct {
		Connector map[string]any `json:"connector"`
	}
	if json.Unmarshal(body, &params) != nil {
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return
	}
	info, err := h.service.InitializeConnection(projectID, volumeID, params.Connector["enforce_multipath"])
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.Is(err, app.ErrConnectionInMaintenance):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"connection_info": info})
	}
}

func (h handler) terminateConnection(w http.ResponseWriter, r *http.Request, projectID, volumeID string) {
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeTerminatePolicy, volumeUnreservePolicy) {
		return
	}
	h.writeAttachResult(w, volumeID, h.service.TerminateConnection(projectID, volumeID, requestSource(r)))
}
