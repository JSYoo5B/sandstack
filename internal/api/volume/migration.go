package volume

import (
	"encoding/json"
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	migrateAction        = "os-migrate_volume"
	volumeAdminMigrate   = "volume_extension:volume_admin_actions:migrate_volume"
	migrationConflictFmt = " status must be available or in-use, must not be migrating, have snapshots, " +
		"be replicated, be part of a group and destination host/cluster must be different than the current one"
)

var (
	migrateSchema = actionSchema(migrateAction, closedObject([]schemaProperty{
		property("host", schemaOf(typeIs("string"), maxLength(maxVolumeTextLength))),
		property("force_host_copy", booleanSchema),
		property("lock_volume", booleanSchema),
	}, required("host")))
	migrateV316Schema = actionSchema(migrateAction, closedObject([]schemaProperty{
		property("host", schemaOf(typeIs("string", "null"), maxLength(maxVolumeTextLength))),
		property("force_host_copy", booleanSchema),
		property("lock_volume", booleanSchema),
		property("cluster", optionalTextSchema),
	}))
)

func (h handler) migrateVolume(
	w http.ResponseWriter, r *http.Request, version Version, projectID, volumeID string, body json.RawMessage,
) {
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeAdminMigrate) {
		return
	}
	var params struct {
		Host       *string         `json:"host"`
		Cluster    *string         `json:"cluster"`
		LockVolume json.RawMessage `json:"lock_volume"`
	}
	_ = json.Unmarshal(body, &params)
	request := app.MigrationRequest{}
	if params.Host != nil {
		request.Host = *params.Host
	}
	missing := "Host field is missing."
	if version.AtLeast(3, 16) {
		missing = "One and only one of cluster and host must be set."
		if params.Cluster != nil {
			request.Cluster = *params.Cluster
		}
	}
	if (request.Cluster != "") == (request.Host != "") {
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid input received: "+missing)
		return
	}
	if params.LockVolume != nil {
		request.LockVolume, _ = parseCinderBoolean(params.LockVolume)
	}
	err := h.service.StartMigration(projectID, volumeID, request)
	var hostErr app.MigrationHostError
	switch {
	case err == nil:
		writeEmptyJSON(w, http.StatusAccepted)
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.As(err, &hostErr):
		writeFault(w, http.StatusBadRequest, "badRequest", hostErr.Error())
	case errors.Is(err, app.ErrMigrationConflict):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: Volume "+volumeID+migrationConflictFmt)
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}
