package volume

import (
	"net/http"
)

func (h handler) volumeAction(w http.ResponseWriter, r *http.Request, projectID string) {
	data, ok := readJSONBody(w, r, "volume action")
	if !ok {
		return
	}
	actions, err := readUniqueObject(data)
	if err != nil || len(actions) != 1 {
		writeFault(w, http.StatusBadRequest, "badRequest", "Expected a single volume action.")
		return
	}
	volumeID := pathParam(r, "volumeID")
	switch {
	case actions["os-extend"] != nil:
		h.extendVolume(w, volumeVersion(r), projectID, volumeID, actions["os-extend"])
	case actions["os-set_bootable"] != nil:
		h.setVolumeBootable(w, projectID, volumeID, actions["os-set_bootable"])
	case actions["os-update_readonly_flag"] != nil:
		h.updateVolumeReadOnly(w, projectID, volumeID, actions["os-update_readonly_flag"])
	case actions["os-retype"] != nil:
		h.retypeVolume(w, projectID, volumeID, actions["os-retype"])
	case actions["os-volume_upload_image"] != nil:
		h.uploadVolumeImage(w, volumeVersion(r), projectID, volumeID, actions["os-volume_upload_image"])
	case actions["os-show_image_metadata"] != nil:
		h.showVolumeImageMetadata(w, projectID, volumeID)
	case actions["os-reserve"] != nil:
		h.reserveVolume(w, projectID, volumeID)
	case actions["os-unreserve"] != nil:
		h.unreserveVolume(w, projectID, volumeID)
	case actions["os-begin_detaching"] != nil:
		h.beginVolumeDetaching(w, projectID, volumeID)
	case actions["os-roll_detaching"] != nil:
		h.rollVolumeDetaching(w, projectID, volumeID)
	case actions[attachAction] != nil:
		h.attachVolume(w, projectID, volumeID, actions[attachAction])
	case actions[detachAction] != nil:
		h.detachVolume(w, projectID, volumeID, actions[detachAction])
	case actions[revertAction] != nil:
		if !versionAllows(w, r, 3, 40) {
			return
		}
		h.revertVolume(w, projectID, volumeID, actions[revertAction])
	default:
		writeFault(w, http.StatusBadRequest, "badRequest", "The volume action is not supported.")
	}
}
