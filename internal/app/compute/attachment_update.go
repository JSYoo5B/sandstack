package compute

import (
	"errors"
	"fmt"
	"slices"

	computedomain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrVolumeBDMNotFound     = errors.New("volume block device mapping not found")
	ErrVolumeNotMigrating    = errors.New("volume is not migrating")
	ErrVolumeSwapUnsupported = errors.New("Swapping a migrating volume is not supported.")
)

// AttachmentUpdateError carries Nova's message for a refused attachment update.
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5507-L5520
var swapStates = []computedomain.Status{
	computedomain.StatusActive, computedomain.StatusPaused, computedomain.StatusResized,
}

type AttachmentUpdateError struct {
	Message string
}

func (e *AttachmentUpdateError) Error() string { return e.Message }

// AttachmentUpdate holds the attachment fields of a volume attachment update.
type AttachmentUpdate struct {
	ID                  *string
	ServerID            *string
	Device              *string
	Tag                 *string
	DeleteOnTermination *bool
}

// UpdateAttachment changes delete_on_termination and refuses changes to the
// other attachment fields.
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L326-L356
func (a *Attachments) UpdateAttachment(
	request ActionRequest, serverID, volumeID string, update AttachmentUpdate,
) error {
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()
	record, ok := a.compute.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	attachment, err := a.volumes.GetAttachment(request.ProjectID, serverID, volumeID)
	if err != nil {
		return ErrVolumeBDMNotFound
	}
	current := describeServerVolume(record.server, attachment)
	switch {
	case update.ID != nil && *update.ID != volumeID:
		return &AttachmentUpdateError{Message: "The id property is not mutable"}
	case update.ServerID != nil && *update.ServerID != serverID:
		return &AttachmentUpdateError{Message: "The serverId property is not mutable"}
	case update.Device != nil && *update.Device != attachment.Device:
		return &AttachmentUpdateError{Message: "The device property is not mutable"}
	case update.Tag != nil && (current.Tag == nil || *update.Tag != *current.Tag):
		return &AttachmentUpdateError{Message: "The tag property is not mutable"}
	}
	if update.DeleteOnTermination == nil {
		return nil
	}
	flag := *update.DeleteOnTermination
	if root := record.server.BootVolume; root != nil && root.VolumeID == volumeID {
		updated := *root
		updated.DeleteOnTermination = flag
		record.server.BootVolume = &updated
		return nil
	}
	mappings := slices.Clone(record.server.AttachedVolumes)
	index := slices.IndexFunc(mappings, func(mapping computedomain.AttachedVolume) bool {
		return mapping.VolumeID == volumeID
	})
	if index < 0 {
		mappings = append(mappings, computedomain.AttachedVolume{VolumeID: volumeID})
		index = len(mappings) - 1
	}
	mappings[index].DeleteOnTermination = flag
	record.server.AttachedVolumes = mappings
	return nil
}

// SwapVolume checks a Cinder-driven swap of an attached volume.
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L280-L324
func (a *Attachments) SwapVolume(request ActionRequest, serverID, oldVolumeID, newVolumeID string) error {
	server, _, ok := a.server(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	old, err := a.volumes.Lookup(request.ProjectID, oldVolumeID)
	if err != nil {
		return err
	}
	if old.MigrationStatus == "" {
		return ErrVolumeNotMigrating
	}
	if _, err := a.volumes.Lookup(request.ProjectID, newVolumeID); err != nil {
		return &AttachmentUpdateError{Message: fmt.Sprintf("Volume %s could not be found.", newVolumeID)}
	}
	if err := request.checkLock(server); err != nil {
		return err
	}
	if err := checkIdleServerState(ErrServerAttachmentState, "swap_volume", server, swapStates); err != nil {
		return err
	}
	if !slices.ContainsFunc(old.Attachments, func(attachment volumedomain.Attachment) bool {
		return attachment.ServerID == serverID
	}) {
		return &InvalidVolumeError{Reason: "Old volume is attached to a different instance."}
	}
	if readWriteAttachments(old) > 1 {
		return &AttachmentUpdateError{Message: multiattachSwapMessage}
	}
	return ErrVolumeSwapUnsupported
}
