package volume

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	resetStatusAction = "os-reset_status"
	forceDeleteAction = "os-force_delete"
	forceDetachAction = "os-force_detach"

	extendCompletionAction = "os-extend_volume_completion"
	unmanageAction         = "os-unmanage"
)

const (
	volumeAdminResetStatusPolicy   = "volume_extension:volume_admin_actions:reset_status"
	volumeAdminForceDeletePolicy   = "volume_extension:volume_admin_actions:force_delete"
	volumeAdminForceDetachPolicy   = "volume_extension:volume_admin_actions:force_detach"
	volumeAdminExtendDonePolicy    = "volume_extension:volume_admin_actions:extend_volume_completion"
	volumeUnmanagePolicy           = "volume_extension:volume_unmanage"
	snapshotAdminResetStatusPolicy = "volume_extension:snapshot_admin_actions:reset_status"
	snapshotAdminForceDeletePolicy = "volume_extension:snapshot_admin_actions:force_delete"
	backupAdminResetStatusPolicy   = "volume_extension:backup_admin_actions:reset_status"
	backupAdminForceDeletePolicy   = "volume_extension:backup_admin_actions:force_delete"
	volumeTerminatePolicy          = "volume_extension:volume_actions:terminate_connection"
)

var (
	volumeStatuses = []string{
		"creating", "available", "deleting", "error", "error_deleting", "error_managing", "managing", "attaching",
		"in-use", "detaching", "maintenance", "restoring-backup", "error_restoring", "reserved",
		"awaiting-transfer", "backing-up", "error_backing-up", "error_extending", "downloading", "uploading",
		"retyping", "extending",
	}
	volumeAttachStatuses    = []string{"attached", "detached"}
	volumeMigrationStatuses = []string{"migrating", "error", "success", "completing", "none", "starting"}
	snapshotStatuses        = []string{
		"error", "available", "creating", "deleting", "deleted", "updating", "error_deleting", "unmanaging",
		"backing-up", "restoring",
	}
	backupResetStatuses = []string{"available", "error"}

	forceDeleteSchema       = actionSchema(forceDeleteAction, nil)
	unmanageSchema          = actionSchema(unmanageAction, nil)
	volumeResetStatusSchema = actionSchema(resetStatusAction, schemaOf(
		typeIs("object"),
		formatIs("validate_volume_reset_body", checkVolumeResetBody),
		properties(
			property("status", optionalStatusSchema("volume_status", "Volume status", pythonTuple(volumeStatuses),
				volumeStatuses)),
			property("attach_status", optionalStatusSchema("volume_attach_status", "Volume attach status",
				"["+quotedList(volumeAttachStatuses)+"]", volumeAttachStatuses)),
			property("migration_status", optionalStatusSchema("volume_migration_status", "Volume migration status",
				pythonTuple(volumeMigrationStatuses), volumeMigrationStatuses)),
		),
		noAdditionalProperties([]string{"status", "attach_status", "migration_status"}),
	))
	snapshotResetStatusSchema = requiredStatusSchema("snapshot_status", "Snapshot status",
		pythonTuple(snapshotStatuses), snapshotStatuses)
	backupResetStatusSchema = requiredStatusSchema("backup_status", "Backup status",
		"["+quotedList(backupResetStatuses)+"]", backupResetStatuses)
	forceDetachSchema = actionSchema(forceDetachAction, closedObject([]schemaProperty{
		property("connector", schemaOf(typeIs("string", "object", "null"))),
		property("attachment_id", schemaOf(typeIs("string", "null"))),
	}))
	extendCompletionSchema = actionSchema(extendCompletionAction, closedObject([]schemaProperty{
		property("error", schemaOf(typeIs("string", "null", "boolean"))),
	}))
)

func statusFormat(name, label, valid string, allowed []string, allowEmpty bool) schemaKeyword {
	return formatIs(name, func(node schemaNode) (bool, *schemaFault) {
		value := node.value
		if value.kind != kindString && value.kind != kindNull {
			return true, nil
		}
		if (value.kind == kindNull || value.text == "") && allowEmpty {
			return true, nil
		}
		if value.kind == kindString && slices.Contains(allowed, strings.ToLower(value.text)) {
			return true, nil
		}
		shown := value.text
		if value.kind == kindNull {
			shown = "None"
		}
		return false, directFault(label + ": " + shown + " is invalid, valid statuses are: " + valid + ".")
	})
}

func optionalStatusSchema(name, label, valid string, allowed []string) jsonSchema {
	return schemaOf(typeIs("string", "null"), statusFormat(name, label, valid, allowed, true))
}

func requiredStatusSchema(name, label, valid string, allowed []string) jsonSchema {
	return actionSchema(resetStatusAction, schemaOf(
		typeIs("object"),
		properties(property("status", schemaOf(typeIs("string"), statusFormat(name, label, valid, allowed, false)))),
		required("status"),
		noAdditionalProperties([]string{"status"}),
	))
}

func checkVolumeResetBody(node schemaNode) (bool, *schemaFault) {
	if node.value.kind != kindObject {
		return true, nil
	}
	for _, field := range []string{"status", "attach_status", "migration_status"} {
		if value, present := node.value.fields[field]; present && pythonTruthy(value) {
			return true, nil
		}
	}
	return false, directFault("Must specify 'status', 'attach_status' or 'migration_status' for update.")
}

func pythonTruthy(value *jsonValue) bool {
	switch value.kind {
	case kindNull:
		return false
	case kindBoolean:
		return value.flag
	case kindNumber:
		number, err := json.Number(value.raw).Float64()
		return err != nil || number != 0
	case kindString:
		return value.text != ""
	case kindArray:
		return len(value.items) > 0
	}
	return len(value.keys) > 0
}

func actionText(data json.RawMessage, field string) string {
	var fields map[string]*string
	if json.Unmarshal(data, &fields) != nil || fields[field] == nil {
		return ""
	}
	return strings.ToLower(*fields[field])
}

func (h handler) adminOwnerProject(r *http.Request, projectID, resourceID string, owner func(string) (string, bool)) string {
	if h.isAdmin(r) {
		if project, ok := owner(resourceID); ok {
			return project
		}
	}
	return projectID
}

func (h handler) volumeAdminAction(
	w http.ResponseWriter, r *http.Request, projectID, volumeID, action string, data []byte, body json.RawMessage,
) {
	projectID = h.adminOwnerProject(r, projectID, volumeID, h.service.VolumeProject)
	switch action {
	case resetStatusAction:
		if checkRequestSchema(w, data, volumeResetStatusSchema) {
			h.resetVolumeStatus(w, r, projectID, volumeID, body)
		}
	case forceDeleteAction:
		if checkRequestSchema(w, data, forceDeleteSchema) {
			h.forceDeleteVolume(w, r, projectID, volumeID)
		}
	case forceDetachAction:
		if checkRequestSchema(w, data, forceDetachSchema) {
			h.forceDetachVolume(w, r, projectID, volumeID, body)
		}
	case migrateAction:
		schema := migrateSchema
		if volumeVersion(r).AtLeast(3, 16) {
			schema = migrateV316Schema
		}
		if checkRequestSchema(w, data, schema) {
			h.migrateVolume(w, r, volumeVersion(r), projectID, volumeID, body)
		}
	case unmanageAction:
		if checkRequestSchema(w, data, unmanageSchema) {
			h.unmanageVolume(w, r, projectID, volumeID)
		}
	case migrateCompletionAction:
		if checkRequestSchema(w, data, migrateCompletionSchema) {
			h.completeVolumeMigration(w, r, projectID, volumeID, body)
		}
	case extendCompletionAction:
		if checkRequestSchema(w, data, extendCompletionSchema) {
			h.completeVolumeExtension(w, r, projectID, volumeID)
		}
	}
}

func (h handler) unmanageVolume(w http.ResponseWriter, r *http.Request, projectID, volumeID string) {
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeUnmanagePolicy, volumeDeletePolicy) {
		return
	}
	err := h.service.Unmanage(
		credentialsOf(r).ProjectID, projectID, volumeID, w.Header().Get("X-Openstack-Request-Id"))
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.Is(err, app.ErrUnmanageEncrypted):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, app.ErrVolumeHasSnapshots), errors.Is(err, app.ErrVolumeStateConflict):
		writeFault(w, http.StatusBadRequest, "badRequest", volumeDeleteConflictMessage)
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	default:
		writeEmptyBody(w, http.StatusAccepted)
	}
}

func (h handler) completeVolumeExtension(w http.ResponseWriter, r *http.Request, projectID, volumeID string) {
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeAdminExtendDonePolicy) {
		return
	}
	err := h.service.CheckExtensionCompletion(projectID, volumeID)
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.Is(err, app.ErrVolumeNotExtending), errors.Is(err, app.ErrExtensionAdminMetadataAbsent):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}

func (h handler) resetVolumeStatus(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, body json.RawMessage,
) {
	if !h.guardVolume(w, r, projectID, volumeID, volumeAdminResetStatusPolicy) {
		return
	}
	reset := app.VolumeStatusReset{
		Status:          actionText(body, "status"),
		AttachStatus:    actionText(body, "attach_status"),
		MigrationStatus: actionText(body, "migration_status"),
	}
	err := h.service.ResetVolumeStatus(projectID, volumeID, reset)
	var stateErr app.ResetStateError
	switch {
	case err == nil:
		writeEmptyJSON(w, http.StatusAccepted)
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.As(err, &stateErr), errors.Is(err, app.ErrResetInUseWithoutAttachments):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}

func (h handler) forceDeleteVolume(w http.ResponseWriter, r *http.Request, projectID, volumeID string) {
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeAdminForceDeletePolicy, volumeDeletePolicy) {
		return
	}
	writeForceDeleteVolume(w, volumeID, h.service.ForceDeleteVolume(projectID, volumeID, false), writeEmptyJSON)
}

func writeForceDeleteVolume(w http.ResponseWriter, volumeID string, err error, accepted func(http.ResponseWriter, int)) {
	switch {
	case err == nil:
		accepted(w, http.StatusAccepted)
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
	case errors.Is(err, app.ErrBackendFrozen):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, app.ErrForceDeleteVolumeConflict), errors.Is(err, app.ErrCascadeSnapshotUpdate):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid volume: "+err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}

func (h handler) forceDetachVolume(
	w http.ResponseWriter, r *http.Request, projectID, volumeID string, body json.RawMessage,
) {
	if !h.guardVolume(w, r, projectID, volumeID, volumeGetPolicy, volumeAdminForceDetachPolicy,
		volumeTerminatePolicy, volumeUnreservePolicy, volumeDetachPolicy) {
		return
	}
	var fields map[string]*string
	_ = json.Unmarshal(body, &fields)
	attachmentID := ""
	if fields["attachment_id"] != nil {
		attachmentID = *fields["attachment_id"]
	}
	h.writeAttachResult(w, volumeID, h.service.ForceDetachVolume(projectID, volumeID, attachmentID, requestSource(r)))
}

func (h handler) snapshotAction(w http.ResponseWriter, r *http.Request, projectID string) {
	data, action, body, ok := readActionBody(w, r, projectID, "snapshot action")
	if !ok {
		return
	}
	snapshotID := pathParam(r, "snapshotID")
	projectID = h.adminOwnerProject(r, projectID, snapshotID, h.service.SnapshotProject)
	switch action {
	case resetStatusAction:
		if !checkRequestSchema(w, data, snapshotResetStatusSchema) ||
			!h.guardSnapshot(w, r, projectID, snapshotID, snapshotAdminResetStatusPolicy) {
			return
		}
		h.writeSnapshotAdminResult(w, snapshotID,
			h.service.ResetSnapshotStatus(projectID, snapshotID, actionText(body, "status")))
	case forceDeleteAction:
		if !checkRequestSchema(w, data, forceDeleteSchema) || !h.guardSnapshot(w, r, projectID, snapshotID,
			snapshotGetPolicy, snapshotAdminForceDeletePolicy, snapshotDeletePolicy) {
			return
		}
		h.writeSnapshotAdminResult(w, snapshotID, h.service.ForceDeleteSnapshot(projectID, snapshotID))
	case updateSnapshotStatusAction:
		h.updateSnapshotStatus(w, r, projectID, snapshotID, data, body)
	case unmanageAction:
		h.unmanageSnapshot(w, r, projectID, snapshotID, data)
	default:
		writeNoSuchAction(w, action)
	}
}

func (h handler) writeSnapshotAdminResult(w http.ResponseWriter, snapshotID string, err error) {
	switch {
	case err == nil:
		writeEmptyJSON(w, http.StatusAccepted)
	case errors.Is(err, app.ErrSnapshotNotFound):
		writeSnapshotNotFound(w, snapshotID)
	case errors.Is(err, app.ErrBackendFrozen):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, app.ErrSnapshotInGroup):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid snapshot: Snapshot  must not be part of a group.")
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}

func (h handler) backupAction(w http.ResponseWriter, r *http.Request, projectID string) {
	data, action, body, ok := readActionBody(w, r, projectID, "backup action")
	if !ok {
		return
	}
	requesterProjectID := projectID
	backupID := pathParam(r, "backupID")
	projectID = h.adminOwnerProject(r, projectID, backupID, h.service.BackupProject)
	var err error
	switch action {
	case resetStatusAction:
		if !checkRequestSchema(w, data, backupResetStatusSchema) ||
			!h.guardBackup(w, r, projectID, backupID, backupGetPolicy, backupAdminResetStatusPolicy) {
			return
		}
		err = h.service.ResetBackupStatus(projectID, backupID, actionText(body, "status"))
	case forceDeleteAction:
		if !checkRequestSchema(w, data, forceDeleteSchema) || !h.guardBackup(w, r, projectID, backupID,
			backupGetPolicy, backupAdminForceDeletePolicy, backupDeletePolicy) {
			return
		}
		err = h.service.ForceDeleteBackup(requesterProjectID, projectID, backupID)
	default:
		writeNoSuchAction(w, action)
		return
	}
	switch {
	case err == nil:
		writeEmptyJSON(w, http.StatusAccepted)
	case errors.Is(err, app.ErrBackupNotFound):
		writeBackupNotFound(w, backupID)
	case errors.Is(err, app.ErrBackupHasDependents):
		writeFault(w, http.StatusBadRequest, "badRequest", "Invalid backup: Incremental backups exist for this backup.")
	case errors.Is(err, app.ErrNoBackupService):
		writeNoBackupService(w)
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
	}
}

func readActionBody(
	w http.ResponseWriter, r *http.Request, projectID, resource string,
) ([]byte, string, json.RawMessage, bool) {
	data, ok := readJSONBody(w, r, resource)
	if !ok {
		return nil, "", nil, false
	}
	if !checkActionPeek(w, r, projectID, data) {
		return nil, "", nil, false
	}
	action, status := peekAction(data)
	actions, err := readLastValueObject(data)
	if status != http.StatusOK || err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", malformedRequestBody)
		return nil, "", nil, false
	}
	return data, action, actions[action], true
}
