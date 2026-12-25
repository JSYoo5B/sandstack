package volume

import (
	"context"
	"errors"
	"net/http"

	"github.com/JSYoo5B/sandstack/internal/api/authtoken"
	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	app "github.com/JSYoo5B/sandstack/internal/app/volume"
)

const (
	volumeCreatePolicy          = "volume:create"
	volumeCreateFromImagePolicy = "volume:create_from_image"
	volumeGetPolicy             = "volume:get"
	volumeGetAllPolicy          = "volume:get_all"
	volumeUpdatePolicy          = "volume:update"
	volumeDeletePolicy          = "volume:delete"
	volumeMultiattachPolicy     = "volume:multiattach"
	multiattachBootablePolicy   = "volume:multiattach_bootable_volume"
	volumeExtendPolicy          = "volume:extend"
	volumeExtendAttachedPolicy  = "volume:extend_attached_volume"
	volumeRevertPolicy          = "volume:revert_to_snapshot"
	volumeReimagePolicy         = "volume:reimage"
	volumeReimageReservedPolicy = "volume:reimage_reserved"
	volumeRetypePolicy          = "volume:retype"
	volumeReadOnlyPolicy        = "volume:update_readonly_flag"
	volumeUploadImagePolicy     = "volume_extension:volume_actions:upload_image"
	volumeUploadPublicPolicy    = "volume_extension:volume_actions:upload_public"
	volumeReservePolicy         = "volume_extension:volume_actions:reserve"
	volumeUnreservePolicy       = "volume_extension:volume_actions:unreserve"
	volumeBeginDetachingPolicy  = "volume_extension:volume_actions:begin_detaching"
	volumeRollDetachingPolicy   = "volume_extension:volume_actions:roll_detaching"
	volumeAttachPolicy          = "volume_extension:volume_actions:attach"
	volumeDetachPolicy          = "volume_extension:volume_actions:detach"
	volumeMetadataGetPolicy     = "volume:get_volume_metadata"
	volumeMetadataCreatePolicy  = "volume:create_volume_metadata"
	volumeMetadataUpdatePolicy  = "volume:update_volume_metadata"
	volumeMetadataDeletePolicy  = "volume:delete_volume_metadata"
)

const (
	snapshotCreatePolicy            = "volume:create_snapshot"
	snapshotGetPolicy               = "volume:get_snapshot"
	snapshotExtendedPolicy          = "volume_extension:extended_snapshot_attributes"
	snapshotGetAllPolicy            = "volume:get_all_snapshots"
	snapshotUpdatePolicy            = "volume:update_snapshot"
	snapshotDeletePolicy            = "volume:delete_snapshot"
	snapshotMetadataGetPolicy       = "volume:get_snapshot_metadata"
	snapshotMetadataUpdatePolicy    = "volume:update_snapshot_metadata"
	snapshotMetadataDeletePolicy    = "volume:delete_snapshot_metadata"
	backupCreatePolicy              = "backup:create"
	backupGetPolicy                 = "backup:get"
	backupGetAllPolicy              = "backup:get_all"
	backupUpdatePolicy              = "backup:update"
	backupDeletePolicy              = "backup:delete"
	backupRestorePolicy             = "backup:restore"
	transferCreatePolicy            = "volume:create_transfer"
	transferGetPolicy               = "volume:get_transfer"
	transferGetAllPolicy            = "volume:get_all_transfers"
	transferAcceptPolicy            = "volume:accept_transfer"
	transferDeletePolicy            = "volume:delete_transfer"
	attachmentCreatePolicy          = "volume:attachment_create"
	attachmentUpdatePolicy          = "volume:attachment_update"
	attachmentDeletePolicy          = "volume:attachment_delete"
	attachmentCompletePolicy        = "volume:attachment_complete"
	messageGetPolicy                = "message:get"
	messageDeletePolicy             = "message:delete"
	messageGetAllPolicy             = "message:get_all"
	groupCreatePolicy               = "group:create"
	groupGetPolicy                  = "group:get"
	groupUpdatePolicy               = "group:update"
	groupDeletePolicy               = "group:delete"
	groupResetStatusPolicy          = "group:reset_status"
	groupSnapshotGetPolicy          = "group:get_group_snapshot"
	groupSnapshotDeletePolicy       = "group:delete_group_snapshot"
	groupSnapshotResetStatusPolicy  = "group:reset_group_snapshot_status"
	groupSnapshotProjectPolicy      = "group:group_snapshot_project_attribute"
	groupSnapshotCreatePolicy       = "group:create_group_snapshot"
	groupGetAllPolicy               = "group:get_all"
	groupSnapshotGetAllPolicy       = "group:get_all_group_snapshots"
	volumeTypeGetPolicy             = "volume_extension:type_get"
	volumeTypeGetAllPolicy          = "volume_extension:type_get_all"
	volumeTypeExtraSpecsListPolicy  = "volume_extension:types_extra_specs:index"
	volumeTypeExtraSpecShowPolicy   = "volume_extension:types_extra_specs:show"
	volumeTypeExtraSpecCreatePolicy = "volume_extension:types_extra_specs:create"
	volumeTypeExtraSpecUpdatePolicy = "volume_extension:types_extra_specs:update"
	volumeTypeExtraSpecDeletePolicy = "volume_extension:types_extra_specs:delete"
	volumeTypeReadSensitivePolicy   = "volume_extension:types_extra_specs:read_sensitive"
	volumeTypeCreatePolicy          = "volume_extension:type_create"
	volumeTypeUpdatePolicy          = "volume_extension:type_update"
	volumeTypeDeletePolicy          = "volume_extension:type_delete"
	volumeTypeExtraSpecsViewPolicy  = "volume_extension:access_types_extra_specs"
	volumeTypeQoSViewPolicy         = "volume_extension:access_types_qos_specs_id"
	volumeTypeAccessViewPolicy      = "volume_extension:volume_type_access"
	volumeTypeAccessAddPolicy       = "volume_extension:volume_type_access:addProjectAccess"
	volumeTypeAccessRemovePolicy    = "volume_extension:volume_type_access:removeProjectAccess"
	volumeTypeAccessListPolicy      = "volume_extension:volume_type_access:get_all_for_type"
	backupProjectAttributePolicy    = "backup:backup_project_attribute"
)

type credentialsKey struct{}

func writePolicyRefusal(w http.ResponseWriter, rule string) {
	writeFault(w, http.StatusForbidden, "forbidden", app.PolicyError{Action: rule}.Error())
}

func requestCredentials(token appidentity.TokenContext) app.Credentials {
	credentials := app.Credentials{
		UserID:          token.UserID,
		UserDomainID:    token.UserDomainID,
		ProjectID:       token.ProjectID,
		ProjectDomainID: token.ProjectDomainID,
		DomainID:        token.DomainID,
		System:          token.System,
	}
	for _, role := range token.Roles {
		credentials.Roles = append(credentials.Roles, role.Name)
	}
	return credentials
}

func withCredentials(r *http.Request, credentials app.Credentials) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), credentialsKey{}, credentials))
}

func credentialsOf(r *http.Request) app.Credentials {
	credentials, _ := r.Context().Value(credentialsKey{}).(app.Credentials)
	return credentials
}

func (h handler) authorize(w http.ResponseWriter, r *http.Request, projectID string, actions ...string) bool {
	var refusal app.PolicyError
	if err := h.authorizeAll(r, projectID, actions...); errors.As(err, &refusal) {
		writePolicyRefusal(w, refusal.Action)
		return false
	}
	return true
}

func (h handler) allowed(r *http.Request, projectID, action string) bool {
	return h.authorizeAll(r, projectID, action) == nil
}

func (h handler) isAdmin(r *http.Request) bool {
	return h.policy.IsAdmin(credentialsOf(r))
}

func requestSource(r *http.Request) app.RequestSource {
	if len(authtoken.ServiceRoles(r)) > 0 {
		return app.ServiceRequest
	}
	return app.UserRequest
}

func (h handler) typeViewer(r *http.Request, projectID string) app.TypeViewer {
	return app.TypeViewer{ProjectID: projectID, Admin: h.isAdmin(r)}
}

// guardVolume answers a refused volume:get as an unknown volume, as Cinder does.
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L598-L609
func (h handler) guardVolume(w http.ResponseWriter, r *http.Request, projectID, volumeID string, actions ...string) bool {
	ownerID, ok := h.volumeOwner(w, projectID, volumeID)
	return ok && h.authorizeVolume(w, r, ownerID, volumeID, actions...)
}

func (h handler) volumeOwner(w http.ResponseWriter, projectID, volumeID string) (string, bool) {
	volume, err := h.service.Lookup(projectID, volumeID)
	switch {
	case errors.Is(err, app.ErrVolumeNotFound):
		writeVolumeNotFound(w, volumeID)
		return "", false
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return "", false
	}
	return volume.ProjectID, true
}

func (h handler) authorizeVolume(
	w http.ResponseWriter, r *http.Request, ownerID, volumeID string, actions ...string,
) bool {
	var refusal app.PolicyError
	switch err := h.authorizeAll(r, ownerID, actions...); {
	case !errors.As(err, &refusal):
		return true
	case refusal.Action == volumeGetPolicy:
		writeVolumeNotFound(w, volumeID)
	default:
		writePolicyRefusal(w, refusal.Action)
	}
	return false
}

func (h handler) guardSnapshot(
	w http.ResponseWriter, r *http.Request, projectID, snapshotID string, actions ...string,
) bool {
	snapshot, err := h.service.GetSnapshot(projectID, snapshotID)
	switch {
	case errors.Is(err, app.ErrSnapshotNotFound):
		writeSnapshotNotFound(w, snapshotID)
		return false
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return false
	}
	return h.authorize(w, r, snapshot.ProjectID, actions...)
}

func (h handler) guardBackup(w http.ResponseWriter, r *http.Request, projectID, backupID string, actions ...string) bool {
	backup, err := h.service.GetBackup(projectID, backupID)
	switch {
	case errors.Is(err, app.ErrBackupNotFound):
		writeBackupNotFound(w, backupID)
		return false
	case err != nil:
		writeFault(w, http.StatusInternalServerError, "computeFault", internalErrorMessage)
		return false
	}
	return h.authorize(w, r, backup.ProjectID, actions...)
}

func (h handler) asVolumeOwner(next projectHandler) projectHandler {
	return h.asResourceOwner("volumeID", h.service.VolumeProject, next)
}

func (h handler) asSnapshotOwner(next projectHandler) projectHandler {
	return h.asResourceOwner("snapshotID", h.service.SnapshotProject, next)
}

func (h handler) asBackupOwner(next projectHandler) projectHandler {
	return h.asResourceOwner("backupID", h.service.BackupProject, next)
}

func (h handler) asTransferOwner(next projectHandler) projectHandler {
	return h.asResourceOwner("transferID", h.service.TransferProject, next)
}

func (h handler) asAttachmentOwner(next projectHandler) projectHandler {
	return h.asResourceOwner("attachmentID", h.service.AttachmentProject, next)
}

func (h handler) asResourceOwner(param string, owner func(string) (string, bool), next projectHandler) projectHandler {
	return func(w http.ResponseWriter, r *http.Request, projectID string) {
		if h.policy.IsAdmin(credentialsOf(r)) {
			if project, ok := owner(pathParam(r, param)); ok {
				projectID = project
			}
		}
		next(w, r, projectID)
	}
}

func (h handler) authorizeAll(r *http.Request, projectID string, actions ...string) error {
	credentials := credentialsOf(r)
	for _, action := range actions {
		if err := h.policy.Authorize(credentials, action, projectID); err != nil {
			return err
		}
	}
	return nil
}

func (h handler) volumeCreateAuthorizer(
	r *http.Request, projectID string, params createVolumeParams,
) func(bool) error {
	return func(fromImage bool) error {
		var actions []string
		if params.snapshotID != "" {
			actions = append(actions, snapshotGetPolicy)
		}
		if params.sourceVolumeID != "" {
			actions = append(actions, volumeGetPolicy)
		}
		if params.backupID != "" {
			actions = append(actions, backupGetPolicy)
		}
		if fromImage {
			return h.authorizeAll(r, projectID, append(actions, volumeCreateFromImagePolicy)...)
		}
		return h.authorizeAll(r, projectID, append(actions, volumeCreatePolicy)...)
	}
}
