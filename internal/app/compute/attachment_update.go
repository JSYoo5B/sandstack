package compute

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	computedomain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var (
	ErrVolumeBDMNotFound     = errors.New("volume block device mapping not found")
	ErrVolumeNotMigrating    = errors.New("volume is not migrating")
	ErrVolumeSwapUnsupported = errors.New("Swapping a migrating volume is not supported.")
	ErrSwapVolumeUnavailable = errors.New("the new volume cannot be attached")
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5507-L5520
var swapStates = []computedomain.Status{
	computedomain.StatusActive, computedomain.StatusPaused, computedomain.StatusResized,
}

// AttachmentUpdateError carries Nova's message for a refused attachment update.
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
	attachment, err := a.volumes.GetAttachment(serverID, volumeID)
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

// SwapVolume replaces an attached volume that Cinder has marked with a
// migration status. A volume still migrating is refused.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L280-L324
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5507-L5581
func (a *Attachments) SwapVolume(request ActionRequest, serverID, oldVolumeID, newVolumeID string) error {
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()
	record, ok := a.compute.find(request.ProjectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	oldOwner := volumeAccess(a.volumes, request.Admin, request.ProjectID, oldVolumeID)
	newOwner := volumeAccess(a.volumes, request.Admin, request.ProjectID, newVolumeID)
	old, err := a.volumes.Lookup(oldOwner, oldVolumeID)
	if err != nil {
		return err
	}
	if old.MigrationStatus == "" {
		return ErrVolumeNotMigrating
	}
	replacement, err := a.volumes.Lookup(newOwner, newVolumeID)
	if err != nil {
		return &AttachmentUpdateError{Message: fmt.Sprintf("Volume %s could not be found.", newVolumeID)}
	}
	if err := request.checkLock(record.server); err != nil {
		return err
	}
	if err := checkIdleServerState(ErrServerAttachmentState, "swap_volume", record.server, swapStates); err != nil {
		return err
	}
	switch {
	case !slices.ContainsFunc(old.Attachments, func(attachment volumedomain.Attachment) bool {
		return attachment.ServerID == serverID
	}):
		return &InvalidVolumeError{Reason: "Old volume is attached to a different instance."}
	case replacement.State == volumedomain.StateInUse:
		return &InvalidVolumeError{Reason: "New volume must be detached in order to swap."}
	case replacement.Size < old.Size:
		return &InvalidVolumeError{Reason: "New volume must be the same size or larger."}
	}
	if err := a.volumes.BeginDetaching(oldOwner, oldVolumeID); err != nil {
		return &InvalidVolumeError{Reason: "Invalid input received: Invalid volume: " + err.Error() + " (HTTP 400)"}
	}
	if readWriteAttachments(old) > 1 {
		if err := a.volumes.RollDetaching(oldOwner, oldVolumeID); err != nil {
			return err
		}
		return &AttachmentUpdateError{Message: multiattachSwapMessage}
	}
	if old.MigrationStatus == "migrating" {
		return ErrVolumeSwapUnsupported
	}
	if _, err := a.volumes.GetAttachment(serverID, oldVolumeID); err != nil {
		return ErrVolumeBDMNotFound
	}
	if err := a.checkVolumeNotAttached(replacement, serverID); err != nil {
		if rollErr := a.volumes.RollDetaching(oldOwner, oldVolumeID); rollErr != nil {
			return rollErr
		}
		return err
	}
	if replacement.State != volumedomain.StateAvailable {
		return ErrSwapVolumeUnavailable
	}
	if a.volumes.UsesLUKS(oldVolumeID) || a.volumes.UsesLUKS(newVolumeID) {
		const unsupported = "NotImplementedError"
		if err := a.failSwap(record, request, oldOwner, oldVolumeID, unsupported); err != nil {
			return err
		}
		a.compute.recordFault(record, computedomain.Fault{
			Code: http.StatusInternalServerError, Message: unsupported, Exception: unsupported,
		})
		return nil
	}
	if record.guestGone {
		return a.failSwap(record, request, oldOwner, oldVolumeID, guestNotFound(record.server))
	}
	if err := a.volumes.SwapAttachment(newOwner, serverID, oldVolumeID, newVolumeID); err != nil {
		return err
	}
	if root := record.server.BootVolume; root != nil && root.VolumeID == oldVolumeID {
		updated := *root
		updated.VolumeID = newVolumeID
		if replacement.Size > old.Size {
			updated.Size = replacement.Size
		}
		record.server.BootVolume = &updated
	}
	mappings := slices.Clone(record.server.AttachedVolumes)
	for i := range mappings {
		if mappings[i].VolumeID == oldVolumeID {
			mappings[i].VolumeID = newVolumeID
		}
	}
	record.server.AttachedVolumes = mappings
	a.compute.recordAction(record, request, computedomain.ActionSwapVolume)
	return nil
}

// failSwap gives the old volume back. The new one keeps nothing of the
// attachment that Nova made for it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L8088-L8145
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2481-L2495
func (a *Attachments) failSwap(
	record *serverRecord, request ActionRequest, owner, volumeID, failure string,
) error {
	if err := a.volumes.RollDetaching(owner, volumeID); err != nil {
		return err
	}
	a.compute.recordAction(record, request, computedomain.ActionSwapVolume)
	setEvents(record, failure, actionEventNames[computedomain.ActionSwapVolume]...)
	return nil
}
