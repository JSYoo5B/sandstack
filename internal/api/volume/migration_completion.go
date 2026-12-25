package volume

import (
	"encoding/json"
	"errors"
	"net/http"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	migrateCompletionAction = "os-migrate_volume_completion"
	volumeAdminMigrateDone  = "volume_extension:volume_admin_actions:migrate_volume_completion"
)

var migrateCompletionSchema = actionSchema(migrateCompletionAction, closedObject([]schemaProperty{
	property("new_volume", uuidSchema),
	property("error", schemaOf(typeIs("string", "null", "boolean"))),
}, required("new_volume")))

func (h handler) completeVolumeMigration(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, body json.RawMessage,
) {
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeAdminMigrateDone) {
		return
	}
	var params struct {
		NewVolume string `json:"new_volume"`
		Error     any    `json:"error"`
	}
	_ = json.Unmarshal(body, &params)
	newProjectID := h.adminOwnerProject(r, projectID, params.NewVolume, h.service.VolumeProject)
	if !h.guardVolume(w, r, newProjectID, params.NewVolume, volumeGetPolicy) {
		return
	}
	failed := truthyJSON(params.Error)
	source, err := h.service.Lookup(projectID, volumeID)
	if errors.Is(err, app.ErrVolumeNotFound) {
		writeVolumeNotFound(w, volumeID)
		return
	}
	if !failed && source.Attached() &&
		!h.authorize(w, r, source.ProjectID, volumeDetachPolicy, volumeAttachPolicy) {
		return
	}
	keptID, err := h.service.CompleteMigration(
		projectID, volumeID, newProjectID, params.NewVolume, failed, requestSource(r))
	if err != nil {
		h.writeAttachResult(w, volumeID, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"save_volume_id": keptID})
}
