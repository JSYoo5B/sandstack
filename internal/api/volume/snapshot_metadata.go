package volume

import (
	"errors"
	"net/http"
	"regexp"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

var snapshotMetadataKey = regexp.MustCompile(`^[a-zA-Z0-9_.: -]{1,255}$`)

func (h handler) showSnapshotMetadata(w http.ResponseWriter, r *http.Request, projectID string) {
	snapshotID := pathParam(r, "snapshotID")
	if !h.guardSnapshot(w, r, projectID, snapshotID, snapshotGetPolicy, snapshotMetadataGetPolicy) {
		return
	}
	snapshot, err := h.service.GetSnapshot(projectID, snapshotID)
	writeSnapshotMetadata(w, snapshotID, snapshot.Metadata, err)
}

func (h handler) changeSnapshotMetadata(
	change func(string, string, map[string]string) (map[string]string, error),
) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		data, ok := readJSONBody(w, r, "snapshot metadata")
		if !ok {
			return
		}
		if !checkRequestSchema(w, data, snapshotMetadataBodySchema) {
			return
		}
		values, err := parseMetadataRequest(data, snapshotMetadataKey)
		if err != nil {
			writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
			return
		}
		snapshotID := pathParam(r, "snapshotID")
		if !h.guardSnapshot(w, r, projectID, snapshotID, snapshotGetPolicy, snapshotMetadataUpdatePolicy) {
			return
		}
		metadata, err := change(projectID, snapshotID, values)
		writeSnapshotMetadata(w, snapshotID, metadata, err)
	}
}

func writeSnapshotMetadata(w http.ResponseWriter, snapshotID string, values map[string]string, err error) {
	switch {
	case errors.Is(err, app.ErrSnapshotNotFound):
		writeSnapshotNotFound(w, snapshotID)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to access snapshot metadata.")
	default:
		writeJSON(w, http.StatusOK, metadataResponse{Metadata: values})
	}
}
