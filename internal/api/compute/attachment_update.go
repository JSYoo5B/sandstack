package compute

import (
	"errors"
	"net/http"

	appcompute "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

const attachmentUpdateVersion = 85

var attachmentVolumeID = schema{typeRule("string"), uuidFormatRule()}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/volume_attachments.py#L73-L104
func attachmentUpdateSchema(version microversion) schema {
	if !version.atLeast(attachmentUpdateVersion) {
		return envelopeSchema("volumeAttachment", schema{
			typeRule("object"),
			propertiesRule(property{"volumeId", attachmentVolumeID}),
			requiredRule("volumeId"),
			closedRule("volumeId"),
		})
	}
	properties := []property{
		{"volumeId", attachmentVolumeID},
		{"device", attachmentDeviceSchema},
		{"tag", serverTagSchema},
		{"delete_on_termination", booleanParameter},
		{"serverId", attachmentVolumeID},
		{"id", attachmentVolumeID},
	}
	names := make([]string, len(properties))
	for i, property := range properties {
		names[i] = property.name
	}
	return envelopeSchema("volumeAttachment", schema{
		typeRule("object"),
		propertiesRule(properties...),
		requiredRule("volumeId"),
		closedRule(names...),
	})
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L358-L388
func (h handler) updateAttachment(w http.ResponseWriter, r *http.Request, scope requestScope) {
	body, ok := readNovaBody(w, r, "volume attachment update")
	if !ok || !validateNovaBody(w, body, attachmentUpdateSchema(scope.version)) {
		return
	}
	fields := body.fields["volumeAttachment"]
	serverID, pathVolumeID := pathParam(r, "serverID"), pathParam(r, "volumeID")
	newVolumeID := fields.fields["volumeId"].text
	owner, found := h.service.Owner(serverID)
	hidden := !scope.admin && !owner.Unscheduled
	if found && scope.projectID == "" && hidden {
		writeFault(w, http.StatusForbidden, "forbidden", "Forbidden")
		return
	}
	if !found || (owner.ProjectID != scope.projectID && hidden) {
		writeServerNotFound(w, r)
		return
	}
	swap := !scope.version.atLeast(attachmentUpdateVersion) || newVolumeID != pathVolumeID
	if swap {
		if !h.authorize(w, scope, "os_compute_api:os-volumes-attachments:swap", policy.Target{}) {
			return
		}
	} else if !h.authorize(w, scope, "os_compute_api:os-volumes-attachments:update",
		policy.Target{"project_id": owner.ProjectID}) {
		return
	}
	request := scope.onProject(owner.ProjectID).actionRequest()
	if scope.version.atLeast(attachmentUpdateVersion) {
		if err := h.attachments.UpdateAttachment(request, serverID, pathVolumeID, attachmentUpdate(fields)); err != nil {
			writeAttachmentUpdateError(w, r, err, pathVolumeID)
			return
		}
	}
	if swap {
		if err := h.attachments.SwapVolume(request, serverID, pathVolumeID, newVolumeID); err != nil {
			writeAttachmentUpdateError(w, r, err, pathVolumeID)
			return
		}
	}
	writeEmpty(w, http.StatusAccepted)
}

func attachmentUpdate(fields pyValue) appcompute.AttachmentUpdate {
	var update appcompute.AttachmentUpdate
	text := func(name string) *string {
		value, ok := fields.field(name)
		if !ok || value.kind != pyString {
			return nil
		}
		return &value.text
	}
	update.ID, update.ServerID, update.Tag = text("id"), text("serverId"), text("tag")
	if device, ok := fields.field("device"); ok {
		update.Device = &device.text
	}
	if flag, ok := fields.field("delete_on_termination"); ok {
		value := flag.flag || booleanValues[flag.text]
		update.DeleteOnTermination = &value
	}
	return update
}

func writeAttachmentUpdateError(w http.ResponseWriter, r *http.Request, err error, volumeID string) {
	var updateErr *appcompute.AttachmentUpdateError
	switch {
	case errors.Is(err, appcompute.ErrVolumeBDMNotFound):
		writeFault(w, http.StatusNotFound, "itemNotFound", "No volume Block Device Mapping with id "+volumeID+".")
	case errors.As(err, &updateErr):
		writeFault(w, http.StatusBadRequest, "badRequest", err.Error())
	case errors.Is(err, appcompute.ErrVolumeNotMigrating):
		writeFault(w, http.StatusConflict, "conflictingRequest",
			"volume "+volumeID+" is not migrating; this API should only be called by Cinder")
	case errors.Is(err, appcompute.ErrSwapVolumeUnavailable):
		writeUnexpectedFault(w, "nova.exception.InvalidInput")
	case errors.Is(err, appcompute.ErrVolumeSwapUnsupported):
		writeFault(w, http.StatusConflict, "conflictingRequest", err.Error())
	default:
		writeAttachmentError(w, r, err, volumeID)
	}
}
