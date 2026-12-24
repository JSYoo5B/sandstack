package volume

import (
	"encoding/json"
	"net/http"
)

func (h handler) volumeAction(w http.ResponseWriter, r *http.Request, projectID string) {
	data, action, body, ok := readActionBody(w, r, projectID, "volume action")
	if !ok {
		return
	}
	actions := map[string]json.RawMessage{action: body}
	volumeID := pathParam(r, "volumeID")
	requesterProjectID := projectID
	projectID = h.adminOwnerProject(r, projectID, volumeID, h.service.VolumeProject)
	switch {
	case actions["os-extend"] != nil:
		h.extendVolume(w, r, volumeVersion(r), requesterProjectID, projectID, volumeID, actions["os-extend"])
	case actions["os-set_bootable"] != nil:
		if checkRequestSchema(w, data, setBootableSchema) {
			h.setVolumeBootable(w, r, projectID, volumeID, actions["os-set_bootable"])
		}
	case actions["os-update_readonly_flag"] != nil:
		h.updateVolumeReadOnly(w, r, projectID, volumeID, actions["os-update_readonly_flag"])
	case actions["os-retype"] != nil:
		if checkRequestSchema(w, data, retypeSchema) {
			h.retypeVolume(w, r, projectID, volumeID, actions["os-retype"])
		}
	case actions["os-volume_upload_image"] != nil:
		schema := uploadImageSchema
		if volumeVersion(r).AtLeast(3, 1) {
			schema = uploadImageV31Schema
		}
		if checkRequestSchema(w, data, schema) && !refusesProjectless(w, requesterProjectID) {
			h.uploadVolumeImage(
				w, r, volumeVersion(r), requesterProjectID, projectID, volumeID, actions["os-volume_upload_image"])
		}
	case actions["os-show_image_metadata"] != nil:
		h.showVolumeImageMetadata(w, r, projectID, volumeID)
	case actions[setImageMetadataAction] != nil:
		h.setImageMetadata(w, r, projectID, volumeID, data, actions[setImageMetadataAction])
	case actions[unsetImageMetadataAction] != nil:
		h.unsetImageMetadata(w, r, projectID, volumeID, data, actions[unsetImageMetadataAction])
	case actions[initializeConnectionAction] != nil:
		if checkRequestSchema(w, data, initializeConnectionSchema) {
			h.initializeConnection(w, r, projectID, volumeID, actions[initializeConnectionAction])
		}
	case actions[terminateConnectionAction] != nil:
		if checkRequestSchema(w, data, terminateConnectionSchema) {
			h.terminateConnection(w, r, projectID, volumeID)
		}
	case actions["os-reserve"] != nil:
		h.reserveVolume(w, r, projectID, volumeID)
	case actions["os-unreserve"] != nil:
		h.unreserveVolume(w, r, projectID, volumeID)
	case actions["os-begin_detaching"] != nil:
		h.beginVolumeDetaching(w, r, projectID, volumeID)
	case actions["os-roll_detaching"] != nil:
		h.rollVolumeDetaching(w, r, projectID, volumeID)
	case actions[attachAction] != nil:
		h.attachVolume(w, r, projectID, volumeID, actions[attachAction])
	case actions[detachAction] != nil:
		h.detachVolume(w, r, projectID, volumeID, actions[detachAction])
	case actions[revertAction] != nil:
		if !versionAllows(w, r, 3, 40) {
			return
		}
		h.revertVolume(w, r, projectID, volumeID, actions[revertAction])
	case actions[reimageAction] != nil:
		if versionAllows(w, r, 3, 68) && checkRequestSchema(w, data, reimageSchema) &&
			!refusesProjectless(w, requesterProjectID) {
			h.reimageVolume(w, r, projectID, volumeID, actions[reimageAction])
		}
	case actions[resetStatusAction] != nil:
		h.volumeAdminAction(w, r, projectID, volumeID, resetStatusAction, data, actions[resetStatusAction])
	case actions[forceDeleteAction] != nil:
		h.volumeAdminAction(w, r, projectID, volumeID, forceDeleteAction, data, actions[forceDeleteAction])
	case actions[forceDetachAction] != nil:
		h.volumeAdminAction(w, r, projectID, volumeID, forceDetachAction, data, actions[forceDetachAction])
	case actions[migrateAction] != nil:
		h.volumeAdminAction(w, r, projectID, volumeID, migrateAction, data, actions[migrateAction])
	case actions[unmanageAction] != nil:
		h.volumeAdminAction(w, r, projectID, volumeID, unmanageAction, data, actions[unmanageAction])
	case actions[migrateCompletionAction] != nil:
		h.volumeAdminAction(w, r, projectID, volumeID, migrateCompletionAction, data, actions[migrateCompletionAction])
	case actions[extendCompletionAction] != nil:
		h.volumeAdminAction(w, r, projectID, volumeID, extendCompletionAction, data, actions[extendCompletionAction])
	default:
		writeNoSuchAction(w, action)
	}
}

// refusesProjectless stops the actions that call the Image API with the token,
// whose rules accept only a project scope.
func refusesProjectless(w http.ResponseWriter, projectID string) bool {
	if projectID != "" {
		return false
	}
	writeProjectRequired(w)
	return true
}
