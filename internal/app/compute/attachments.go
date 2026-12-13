package compute

import (
	"errors"
	"fmt"
	"slices"

	computedomain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

var ErrServerAttachmentState = errors.New(
	"volume attachment changes require an active, paused, stopped, or resized server")

var attachStates = []computedomain.Status{
	computedomain.StatusActive, computedomain.StatusPaused, computedomain.StatusShutoff, computedomain.StatusResized,
}

var detachRefusedStates = []computedomain.Status{computedomain.StatusSuspended, computedomain.StatusRescued}

// InvalidVolumeError carries Nova's message for a volume rejected with 400.
type InvalidVolumeError struct {
	Reason string
}

func (e *InvalidVolumeError) Error() string { return "Invalid volume: " + e.Reason }

type attachmentVolumes interface {
	attachmentLookup
	Lookup(projectID, volumeID string) (volumedomain.Volume, error)
	Attach(projectID, serverID, volumeID, device string) (volumedomain.Attachment, error)
	GetAttachment(projectID, serverID, volumeID string) (volumedomain.Attachment, error)
	Detach(projectID, serverID, volumeID string) error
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

func (a *Attachments) Attach(
	request ActionRequest, serverID, volumeID, device string,
) (volumedomain.Attachment, error) {
	return a.attach(request, serverID, volumeID, device, attachStates)
}

// AttachIncludingOffloaded also accepts a shelved-offloaded server, as Nova
// does from microversion 2.20.
func (a *Attachments) AttachIncludingOffloaded(
	request ActionRequest, serverID, volumeID, device string,
) (volumedomain.Attachment, error) {
	return a.attach(request, serverID, volumeID, device,
		append(slices.Clone(attachStates), computedomain.StatusShelvedOffloaded))
}

// AttachTagged attaches with a device tag, which Nova refuses for a
// shelved-offloaded server.
func (a *Attachments) AttachTagged(
	request ActionRequest, serverID, volumeID, device string,
) (volumedomain.Attachment, error) {
	return a.attachChecked(request, serverID, volumeID, device,
		append(slices.Clone(attachStates), computedomain.StatusShelvedOffloaded), true)
}

func (a *Attachments) attach(
	request ActionRequest, serverID, volumeID, device string, allowed []computedomain.Status,
) (volumedomain.Attachment, error) {
	return a.attachChecked(request, serverID, volumeID, device, allowed, false)
}

func (a *Attachments) attachChecked(
	request ActionRequest, serverID, volumeID, device string, allowed []computedomain.Status, tagged bool,
) (volumedomain.Attachment, error) {
	// Hold the live server state steady until the volume mutation completes.
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()
	record, ok := a.compute.find(request.ProjectID, serverID)
	if !ok {
		return volumedomain.Attachment{}, ErrServerNotFound
	}
	if err := request.checkLock(record.server); err != nil {
		return volumedomain.Attachment{}, err
	}
	if !slices.Contains(allowed, record.server.Status()) {
		return volumedomain.Attachment{}, ErrServerAttachmentState
	}
	if volume, err := a.volumes.Lookup(request.ProjectID, volumeID); err == nil {
		if attachment := volume.Attachment; attachment.ID != "" && !attachment.Legacy && !attachment.Managed {
			return volumedomain.Attachment{}, &InvalidVolumeError{Reason: fmt.Sprintf(
				"volume %s is already attached to instances: %s", volume.ID, attachment.ServerID)}
		}
		if tagged && record.server.Status() == computedomain.StatusShelvedOffloaded {
			return volumedomain.Attachment{}, ErrTaggedAttachToShelved
		}
	}
	attachment, err := a.volumes.Attach(request.ProjectID, serverID, volumeID, device)
	if err != nil {
		return volumedomain.Attachment{}, err
	}
	a.compute.recordAction(record, request, computedomain.ActionAttachVolume)
	return attachment, nil
}

func (a *Attachments) Get(projectID, serverID, volumeID string) (volumedomain.Attachment, error) {
	if !a.ownsServer(projectID, serverID) {
		return volumedomain.Attachment{}, ErrServerNotFound
	}
	return a.volumes.GetAttachment(projectID, serverID, volumeID)
}

func (a *Attachments) List(projectID, serverID string) ([]volumedomain.Attachment, error) {
	if !a.ownsServer(projectID, serverID) {
		return nil, ErrServerNotFound
	}
	return a.volumes.ListAttachments(projectID, serverID), nil
}

func (a *Attachments) Detach(request ActionRequest, serverID, volumeID string) error {
	projectID := request.ProjectID
	a.compute.mu.Lock()
	defer a.compute.mu.Unlock()
	record, ok := a.compute.find(projectID, serverID)
	if !ok {
		return ErrServerNotFound
	}
	server := record.server
	if server.BootVolume != nil && server.BootVolume.VolumeID == volumeID {
		if _, err := a.volumes.GetAttachment(projectID, serverID, volumeID); err != nil {
			return err
		}
		return ErrRootVolumeDetach
	}
	lockErr := request.checkLock(server)
	if lockErr != nil || slices.Contains(detachRefusedStates, server.Status()) {
		if _, err := a.volumes.GetAttachment(projectID, serverID, volumeID); err != nil {
			return err
		}
		if lockErr != nil {
			return lockErr
		}
		return ErrServerAttachmentState
	}
	if err := a.volumes.Detach(projectID, serverID, volumeID); err != nil {
		return err
	}
	a.compute.recordAction(record, request, computedomain.ActionDetachVolume)
	return nil
}

func (a *Attachments) ownsServer(projectID, serverID string) bool {
	a.compute.mu.RLock()
	defer a.compute.mu.RUnlock()
	_, ok := a.compute.find(projectID, serverID)
	return ok
}
