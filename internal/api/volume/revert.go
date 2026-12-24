package volume

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const revertAction = "revert"

func parseRevertRequest(data json.RawMessage) (*string, string) {
	fields, ok := jsonObject(data)
	if !ok {
		return nil, invalidActionInput(revertAction, data, pythonRepr(data)+" is not of type 'object'")
	}
	raw, present := fields["snapshot_id"]
	if !present || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, ""
	}
	value, valid := jsonString(raw)
	if !valid {
		return nil, invalidActionInput("snapshot_id", raw, pythonRepr(raw)+" is not of type 'string', 'null'")
	}
	return &value, ""
}

func (h handler) revertVolume(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, data json.RawMessage,
) {
	snapshotID, message := parseRevertRequest(data)
	if message != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", message)
		return
	}
	ownerID, ok := h.volumeOwner(w, projectID, volumeID)
	if !ok || !h.authorize(w, r, ownerID, volumeGetPolicy) {
		return
	}
	authorize := func() error { return h.authorizeAll(r, projectID, volumeRevertPolicy) }
	var refusal app.PolicyError
	requested := "None"
	if snapshotID != nil {
		requested = *snapshotID
	}
	revertPrefix := "Can't revert volume " + volumeID + " to its latest snapshot " + requested + ". "
	switch err := h.service.RevertToSnapshotAuthorized(projectID, volumeID, snapshotID, h.isAdmin(r), authorize); {
	case err == nil:
		writeEmptyJSON(w, http.StatusAccepted)
	case errors.As(err, &refusal):
		writePolicyRefusal(w, refusal.Action)
	case errors.Is(err, app.ErrVolumeNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume "+volumeID+" could not be found.")
	case errors.Is(err, app.ErrVolumeHasNoSnapshots):
		writeFault(w, http.StatusBadRequest, "badRequest", "Volume "+volumeID+" doesn't have any snapshots.")
	case errors.Is(err, app.ErrSnapshotNotLatest):
		writeFault(w, http.StatusBadRequest, "badRequest",
			"Specified snapshot "+requested+" is None or not the latest one of volume "+volumeID+".")
	case errors.Is(err, app.ErrRevertSizeMismatch):
		writeFault(w, http.StatusBadRequest, "badRequest",
			revertPrefix+"The volume size must be equal to the snapshot size.")
	case errors.Is(err, app.ErrVolumeStateConflict):
		writeFault(w, http.StatusConflict, "conflictingRequest",
			"Invalid volume: "+revertPrefix+"Volume's status must be 'available'.")
	case errors.Is(err, app.ErrSnapshotStateConflict):
		writeFault(w, http.StatusConflict, "conflictingRequest",
			"Invalid snapshot: "+revertPrefix+"Snapshot's status must be 'available'.")
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to revert the volume.")
	}
}
