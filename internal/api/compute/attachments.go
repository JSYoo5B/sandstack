package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

const (
	shelvedAttachmentVersion             = 20
	multiattachVersion                   = 60
	deviceTagViewVersion                 = 70
	attachmentDeleteOnTerminationVersion = 79
	attachmentIdentifiersVersion         = 89
	acceptedAttachmentVersion            = 101
)

type attachmentBody struct {
	ID       string `json:"id,omitempty"`
	VolumeID string `json:"volumeId"`
	ServerID string `json:"serverId"`
}

type createdAttachmentBody struct {
	attachmentBody
	Device *string `json:"device"`
}

type attachmentResponse struct {
	Attachment any `json:"volumeAttachment"`
}

func attachedDevice(attachment appcompute.ServerVolume) *string {
	if attachment.Device == "" {
		return nil
	}
	return &attachment.Device
}

// describeCreatedAttachment always names the device, as null when Nova has not
// chosen one.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L257-L277
func describeCreatedAttachment(attachment appcompute.ServerVolume, version microversion) any {
	return versionedView(createdAttachmentBody{
		attachmentBody: attachmentBody{
			ID: attachment.VolumeID, VolumeID: attachment.VolumeID, ServerID: attachment.ServerID,
		},
		Device: attachedDevice(attachment),
	}, attachmentFields(attachment, version))
}

func attachmentFields(attachment appcompute.ServerVolume, version microversion) []viewField {
	var fields []viewField
	if version.atLeast(deviceTagViewVersion) {
		fields = append(fields, viewField{key: "tag", value: attachment.Tag})
	}
	if version.atLeast(attachmentDeleteOnTerminationVersion) {
		fields = append(fields, viewField{key: "delete_on_termination", value: attachment.DeleteOnTermination})
	}
	return fields
}

// describeAttachment leaves out the device of an attachment without one, such
// as a volume attached to a shelved offloaded server.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L36-L76
func describeAttachment(attachment appcompute.ServerVolume, version microversion) any {
	body := attachmentBody{ID: attachment.VolumeID, VolumeID: attachment.VolumeID, ServerID: attachment.ServerID}
	var fields []viewField
	if attachment.Device != "" {
		fields = append(fields, viewField{key: "device", value: attachment.Device})
	}
	fields = append(fields, attachmentFields(attachment, version)...)
	if version.atLeast(attachmentIdentifiersVersion) {
		body.ID = ""
		fields = append(fields,
			viewField{key: "attachment_id", value: attachment.ID},
			viewField{key: "bdm_uuid", value: attachment.BDMUUID()})
	}
	return versionedView(body, fields)
}

func (h handler) createAttachment(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "attachment")
	if !ok || !validateNovaBody(w, body, attachmentCreateSchema(scope.version)) {
		return
	}
	request := attachmentRequestOf(body)

	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-volumes-attachments:create")
	if !allowed {
		return
	}
	accepted := scope.version.atLeast(acceptedAttachmentVersion)
	attachment, err := h.attachments.AttachVolume(scope.actionRequest(), pathParam(r, "serverID"),
		appcompute.VolumeAttach{
			VolumeID:            request.volumeID,
			Tag:                 request.tag,
			DeleteOnTermination: request.deleteOnTermination,
			ShelvedOffloaded:    scope.version.atLeast(shelvedAttachmentVersion),
			DeferReservation:    accepted,
		})
	if err != nil {
		writeAttachmentError(w, r, err, request.volumeID)
		return
	}
	if accepted {
		writeEmpty(w, http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusOK, attachmentResponse{Attachment: describeCreatedAttachment(attachment, scope.version)})
}

func (h handler) showAttachment(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-volumes-attachments:show")
	if !allowed {
		return
	}
	attachment, err := h.attachments.Get(scope.projectID, pathParam(r, "serverID"), pathParam(r, "volumeID"))
	if errors.Is(err, appvolume.ErrVolumeNotFound) {
		err = appvolume.ErrAttachmentNotFound
	}
	if err != nil {
		writeAttachmentError(w, r, err, pathParam(r, "volumeID"))
		return
	}
	writeJSON(w, http.StatusOK, attachmentResponse{Attachment: describeAttachment(attachment, scope.version)})
}

var limitQuery = schema{propertiesRule(property{"limit", multiParam(nonNegativeIntegerParameter)})}

var attachmentListQuery = schema{propertiesRule(
	property{"limit", multiParam(nonNegativeIntegerParameter)},
	property{"offset", multiParam(nonNegativeIntegerParameter)},
)}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L106-L144
func (h handler) listAttachments(w http.ResponseWriter, r *http.Request, scope requestScope) {
	if fault := checkQuerySchema(r, attachmentListQuery); fault != "" {
		writeFault(w, http.StatusBadRequest, "badRequest", fault)
		return
	}
	offset, limit, err := limitedPage(webob.Query(r.URL.RawQuery))
	if err != nil {
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
		return
	}
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-volumes-attachments:index")
	if !allowed {
		return
	}
	attachments, err := h.attachments.List(scope.projectID, pathParam(r, "serverID"))
	if err != nil {
		writeAttachmentError(w, r, err, "")
		return
	}
	offset = min(offset, len(attachments))
	attachments = attachments[offset : offset+min(len(attachments)-offset, limit)]
	response := struct {
		Attachments []any `json:"volumeAttachments"`
	}{Attachments: make([]any, len(attachments))}
	for i, attachment := range attachments {
		response.Attachments[i] = describeAttachment(attachment, scope.version)
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handler) deleteAttachment(w http.ResponseWriter, r *http.Request, scope requestScope) {
	scope, allowed := h.authorizeServer(w, r, scope, "os_compute_api:os-volumes-attachments:delete")
	if !allowed {
		return
	}
	if err := h.attachments.DetachVolume(
		scope.actionRequest(), pathParam(r, "serverID"), pathParam(r, "volumeID"),
		scope.version.atLeast(shelvedAttachmentVersion),
	); err != nil {
		writeAttachmentError(w, r, err, pathParam(r, "volumeID"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeEmpty(w, http.StatusAccepted)
}

func writeAttachmentError(w http.ResponseWriter, r *http.Request, err error, volumeID string) {
	action := "attach_volume"
	switch r.Method {
	case http.MethodDelete:
		action = "detach_volume"
	case http.MethodPut:
		action = "swap_volume"
	}
	switch {
	case errors.As(err, new(*appcompute.UnqualifiedStateError)):
		writeFault(w, http.StatusConflict, "conflictingRequest", invalidStateFault(pathParam(r, "serverID"), action))
	case errors.Is(err, appcompute.ErrServerNotFound):
		writeServerNotFound(w, r)
	case errors.Is(err, appvolume.ErrVolumeNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "Volume "+volumeID+" could not be found.")
	case errors.Is(err, appvolume.ErrAttachmentNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound",
			"Instance "+pathParam(r, "serverID")+" is not attached to volume "+volumeID)
	case errors.Is(err, appvolume.ErrTooManyDiskDevices):
		writeFault(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, appvolume.ErrVolumeStateConflict),
		errors.Is(err, appcompute.ErrServerAttachmentState), errors.Is(err, appcompute.ErrServerLocked),
		errors.Is(err, appcompute.ErrServiceUnavailable):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	case errors.As(err, new(*appcompute.InvalidVolumeError)),
		errors.As(err, new(*appcompute.VolumeInputError)),
		errors.Is(err, appcompute.ErrRootVolumeDetach), errors.Is(err, appcompute.ErrTaggedAttachToShelved),
		errors.Is(err, appcompute.ErrMultiattachMicroversion), errors.Is(err, appcompute.ErrMultiattachShelved):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	default:
		writeFault(w, http.StatusInternalServerError, "computeFault", "Unable to process the attachment request.")
	}
}
