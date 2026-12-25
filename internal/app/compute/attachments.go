package compute

import (
	"cmp"
	"crypto/sha1"
	"errors"
	"fmt"
	"slices"
	"strings"

	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	computedomain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrServerAttachmentState = errors.New(
	"volume attachment changes require an active, paused, stopped, or resized server")

var attachStates = []computedomain.Status{
	computedomain.StatusActive, computedomain.StatusPaused, computedomain.StatusShutoff, computedomain.StatusResized,
	computedomain.StatusSoftDeleted, computedomain.StatusShelved,
}

var detachStates = append(slices.Clone(attachStates), computedomain.StatusShelvedOffloaded)

// InvalidVolumeError carries Nova's message for a volume rejected with 400.
type InvalidVolumeError struct {
	Reason string
}

func (e *InvalidVolumeError) Error() string { return "Invalid volume: " + e.Reason }

type VolumeInputError struct {
	Reason string
}

func (e *VolumeInputError) Error() string {
	return "Invalid input received: Invalid volume: " + e.Reason + " (HTTP 400)"
}

type attachmentVolumes interface {
	attachmentLookup
	volumeOwners
	Lookup(projectID, volumeID string) (volumedomain.Volume, error)
	Attach(projectID, serverID, volumeID string) (volumedomain.Attachment, error)
	AttachUnnamed(projectID, serverID, volumeID string) (volumedomain.Attachment, error)
	GetAttachment(serverID, volumeID string) (volumedomain.Attachment, error)
	Detach(serverID, volumeID string) error
	ReleaseAttachment(serverID, volumeID string) error
	Delete(projectID, volumeID string) error
	BeginDetaching(projectID, volumeID string) error
	RollDetaching(projectID, volumeID string) error
	SwapAttachment(projectID, serverID, volumeID, newVolumeID string) error
	UsesLUKS(volumeID string) bool
}

// Attachments validates the server before changing or reading its volumes.
type Attachments struct {
	compute *Service
	volumes attachmentVolumes
}

func NewAttachments(compute *Service, volumes attachmentVolumes) *Attachments {
	return &Attachments{compute: compute, volumes: volumes}
}

var ErrTaggedAttachToShelved = errors.New(
	"Tagged volume attachment is not supported for shelved-offloaded instances.")

type VolumeAttach struct {
	VolumeID            string
	Tag                 *string
	DeleteOnTermination bool
	ShelvedOffloaded    bool
	DeferReservation    bool
}

type ServerVolume struct {
	volumedomain.Attachment
	Tag                 *string
	DeleteOnTermination bool
}

// BDMUUID names the server's block device mapping, which outlives the
// attachments a rebuild replaces.
func (v ServerVolume) BDMUUID() string {
	sum := sha1.Sum([]byte("block_device_mapping:" + cmp.Or(v.Attachment.MappingID, v.Attachment.ID)))
	sum[6] = sum[6]&0x0f | 0x50
	sum[8] = sum[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

func (a *Attachments) Attach(
	request ActionRequest, serverID, volumeID string,
) (volumedomain.Attachment, error) {
	attached, err := a.AttachVolume(request, serverID, VolumeAttach{VolumeID: volumeID})
	return attached.Attachment, err
}

func (a *Attachments) AttachVolume(request ActionRequest, serverID string, spec VolumeAttach) (ServerVolume, error) {
	allowed := attachStates
	if spec.ShelvedOffloaded {
		allowed = append(slices.Clone(attachStates), computedomain.StatusShelvedOffloaded)
	}
	// Hold the live server state steady until the volume mutation completes.
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()
	record, ok := a.compute.find(request.ProjectID, serverID)
	if !ok {
		return ServerVolume{}, ErrServerNotFound
	}
	if !spec.ShelvedOffloaded {
		if err := refuseShelvedOffloaded("attach_volume", record.server); err != nil {
			return ServerVolume{}, err
		}
	}
	if err := request.checkLock(record.server); err != nil {
		return ServerVolume{}, err
	}
	if err := checkIdleServerState(ErrServerAttachmentState, "attach_volume", record.server, allowed); err != nil {
		return ServerVolume{}, err
	}
	owner := volumeAccess(a.volumes, request.Admin, request.ProjectID, spec.VolumeID)
	if volume, err := a.volumes.Lookup(owner, spec.VolumeID); err == nil {
		if err := a.checkVolumeNotAttached(volume, serverID); err != nil {
			return ServerVolume{}, err
		}
		offloaded := record.server.Status() == computedomain.StatusShelvedOffloaded
		switch {
		case offloaded && spec.Tag != nil:
			return ServerVolume{}, ErrTaggedAttachToShelved
		case offloaded && volume.Multiattach:
			return ServerVolume{}, ErrMultiattachShelved
		case volume.Multiattach && !request.SupportsMultiattach:
			return ServerVolume{}, ErrMultiattachMicroversion
		}
	}
	var attachment volumedomain.Attachment
	var err error
	if record.server.Status() == computedomain.StatusShelvedOffloaded {
		attachment, err = a.volumes.AttachUnnamed(owner, serverID, spec.VolumeID)
	} else {
		attachment, err = a.volumes.Attach(owner, serverID, spec.VolumeID)
	}
	if spec.DeferReservation && record.server.Status() != computedomain.StatusShelvedOffloaded &&
		reservationFailure(err) {
		return ServerVolume{}, nil
	}
	if errors.Is(err, appvolume.ErrVolumeStateConflict) {
		if volume, lookupErr := a.volumes.Lookup(owner, spec.VolumeID); lookupErr == nil &&
			volume.State != volumedomain.StateAvailable && volume.State != volumedomain.StateDownloading {
			if strings.Contains(string(volume.State), "error") {
				return ServerVolume{}, &VolumeInputError{Reason: appvolume.AttachmentErrorStateError{
					Operation: "created", VolumeID: volume.ID, State: volume.State,
				}.Error()}
			}
			allowed := "available or downloading"
			if volume.Multiattach {
				allowed = "available or in-use or downloading"
			}
			return ServerVolume{}, &VolumeInputError{Reason: fmt.Sprintf(
				"Volume %s status must be %s to reserve, but the current status is %s.",
				volume.ID, allowed, volume.State)}
		}
	}
	if err != nil {
		return ServerVolume{}, err
	}
	if record.server.Status() == computedomain.StatusShelvedOffloaded {
		record.retained = append(slices.Clone(record.retained), attachment)
	}
	if record.guestGone {
		a.failAttachWithoutGuest(record, request, spec.VolumeID)
		return ServerVolume{Attachment: attachment, Tag: spec.Tag, DeleteOnTermination: spec.DeleteOnTermination}, nil
	}
	mapping := computedomain.AttachedVolume{
		VolumeID: attachment.VolumeID, Tag: spec.Tag, DeleteOnTermination: spec.DeleteOnTermination,
	}
	record.server.AttachedVolumes = append(slices.DeleteFunc(slices.Clone(record.server.AttachedVolumes),
		func(existing computedomain.AttachedVolume) bool { return existing.VolumeID == mapping.VolumeID }), mapping)
	a.compute.recordAction(record, request, computedomain.ActionAttachVolume)
	return ServerVolume{Attachment: attachment, Tag: spec.Tag, DeleteOnTermination: spec.DeleteOnTermination}, nil
}

// failAttachWithoutGuest gives the volume back after the request was accepted.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7867-L7920
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2360-L2362
func (a *Attachments) failAttachWithoutGuest(record *serverRecord, request ActionRequest, volumeID string) {
	_ = a.volumes.ReleaseAttachment(record.server.ID, volumeID)
	a.compute.recordAction(record, request, computedomain.ActionAttachVolume)
	setEvents(record, guestNotFound(record.server),
		actionEventNames[computedomain.ActionAttachVolume]...)
}

// reservationFailure reports the refusals Nova meets after it has accepted an
// asynchronous attach.
func reservationFailure(err error) bool {
	return errors.Is(err, appvolume.ErrVolumeStateConflict) ||
		errors.Is(err, appvolume.ErrTooManyDiskDevices)
}

func (a *Attachments) Get(projectID, serverID, volumeID string) (ServerVolume, error) {
	server, attachments, ok := a.server(projectID, serverID)
	if !ok {
		return ServerVolume{}, ErrServerNotFound
	}
	for _, attachment := range attachments {
		if attachment.VolumeID == volumeID {
			return describeServerVolume(server, attachment), nil
		}
	}
	_, err := a.volumes.GetAttachment(serverID, volumeID)
	return ServerVolume{}, err
}

func (a *Attachments) List(projectID, serverID string) ([]ServerVolume, error) {
	server, attachments, ok := a.server(projectID, serverID)
	if !ok {
		return nil, ErrServerNotFound
	}
	described := make([]ServerVolume, len(attachments))
	for i, attachment := range attachments {
		described[i] = describeServerVolume(server, attachment)
	}
	return described, nil
}

func describeServerVolume(server computedomain.Server, attachment volumedomain.Attachment) ServerVolume {
	described := ServerVolume{Attachment: attachment}
	if root := server.BootVolume; root != nil && root.VolumeID == attachment.VolumeID {
		described.Tag = root.Tag
		described.DeleteOnTermination = root.DeleteOnTermination
		return described
	}
	for _, mapping := range server.AttachedVolumes {
		if mapping.VolumeID == attachment.VolumeID {
			described.Tag = mapping.Tag
			described.DeleteOnTermination = mapping.DeleteOnTermination
		}
	}
	return described
}

func (a *Attachments) Detach(request ActionRequest, serverID, volumeID string) error {
	return a.DetachVolume(request, serverID, volumeID, true)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L390-L420
func (a *Attachments) DetachVolume(
	request ActionRequest, serverID, volumeID string, shelvedOffloaded bool,
) error {
	projectID := request.ProjectID
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()
	record, ok := a.compute.find(projectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := record.server
	if !shelvedOffloaded {
		if err := refuseShelvedOffloaded("detach_volume", server); err != nil {
			return err
		}
	}
	owner := volumeAccess(a.volumes, request.Admin, projectID, volumeID)
	if current, found := a.volumes.VolumeProject(volumeID); found && current != owner {
		return appvolume.ErrVolumeNotFound
	}
	retains := func(attachment volumedomain.Attachment) bool { return attachment.VolumeID == volumeID }
	retained := slices.ContainsFunc(record.retained, retains)
	orphaned := record.orphans(a.volumes.OrphanedAttachments(serverID), volumeID)
	if server.BootVolume != nil && server.BootVolume.VolumeID == volumeID {
		if _, err := a.volumes.GetAttachment(serverID, volumeID); err != nil {
			if !retained && !orphaned {
				return err
			}
			if _, err := a.volumes.Lookup(owner, volumeID); err != nil {
				return err
			}
		}
		return ErrRootVolumeDetach
	}
	lockErr := request.checkLock(server)
	stateErr := checkIdleServerState(ErrServerAttachmentState, "detach_volume", server, detachStates)
	if lockErr != nil || stateErr != nil {
		if _, err := a.volumes.GetAttachment(serverID, volumeID); err != nil && !retained && !orphaned {
			return err
		}
		if lockErr != nil {
			return lockErr
		}
		return stateErr
	}
	if a.compute.computeHost.down() && server.Status() != computedomain.StatusShelvedOffloaded {
		if _, err := a.volumes.GetAttachment(serverID, volumeID); err != nil && !retained && !orphaned {
			return err
		}
		return ErrServiceUnavailable
	}
	if server.Status() == computedomain.StatusShelvedOffloaded {
		if _, err := a.volumes.Lookup(owner, volumeID); err != nil {
			return err
		}
		if _, err := a.volumes.GetAttachment(serverID, volumeID); err != nil && !retained && !orphaned {
			return err
		}
		// Nova only deletes the attachment here and ignores a failure.
		_ = a.volumes.ReleaseAttachment(serverID, volumeID)
	} else {
		if _, err := a.volumes.GetAttachment(serverID, volumeID); orphaned || retained && err != nil {
			if _, err := a.volumes.Lookup(owner, volumeID); err != nil {
				return err
			}
			if a.volumes.BeginDetaching(owner, volumeID) != nil {
				return notDetachable()
			}
			// Nova ignores that the attachment is gone, so the volume stays detaching.
			//
			// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/volume/cinder.py#L789-L808
			_ = a.volumes.ReleaseAttachment(serverID, volumeID)
		} else {
			if err := a.checkDetachable(owner, serverID, volumeID); err != nil {
				return err
			}
			if err := a.volumes.Detach(serverID, volumeID); err != nil {
				return err
			}
		}
	}
	// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5408-L5435
	if server.Status() == computedomain.StatusShelvedOffloaded &&
		slices.ContainsFunc(server.AttachedVolumes, func(mapping computedomain.AttachedVolume) bool {
			return mapping.VolumeID == volumeID && mapping.DeleteOnTermination
		}) {
		_ = a.volumes.Delete(owner, volumeID)
	}
	record.retained = slices.DeleteFunc(slices.Clone(record.retained), retains)
	record.server.AttachedVolumes = slices.DeleteFunc(slices.Clone(record.server.AttachedVolumes),
		func(mapping computedomain.AttachedVolume) bool { return mapping.VolumeID == volumeID })
	a.compute.recordAction(record, request, computedomain.ActionDetachVolume)
	return nil
}

// refuseShelvedOffloaded is the refusal of old microversions, which comes
// before the lock and the volume lookup.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L79-L89
func refuseShelvedOffloaded(method string, server computedomain.Server) error {
	if server.Status() != computedomain.StatusShelvedOffloaded {
		return nil
	}
	return &stateRefusal{sentinel: ErrServerAttachmentState, message: fmt.Sprintf(
		"Cannot '%s' instance %s while it is in vm_state %s", method, server.ID, vmState(server.Status()))}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L799-L816
func (a *Attachments) checkDetachable(owner, serverID, volumeID string) error {
	if _, err := a.volumes.GetAttachment(serverID, volumeID); err != nil {
		return err
	}
	volume, err := a.volumes.Lookup(owner, volumeID)
	if err != nil || volume.State == volumedomain.StateInUse || volume.MigrationStatus == "migrating" {
		return err
	}
	return notDetachable()
}

func notDetachable() error {
	return &InvalidVolumeError{Reason: (&VolumeInputError{Reason: "Unable to detach volume. " +
		"Volume status must be 'in-use' and attach_status must be 'attached' to detach."}).Error()}
}

func (a *Attachments) server(
	projectID, serverID string,
) (computedomain.Server, []volumedomain.Attachment, bool) {
	a.compute.mu.RLock()
	defer a.compute.mu.RUnlock()
	record, ok := a.compute.find(projectID, serverID)
	if !ok {
		return computedomain.Server{}, nil, false
	}
	attachments := record.attachments(
		a.volumes.ListAttachments(serverID), a.volumes.OrphanedAttachments(serverID)...,
	)
	return cloneServer(record.server), attachments, true
}
