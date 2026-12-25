package compute

import (
	"net/http"

	computedomain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// VolumeEvents delivers Block Storage's volume events to servers.
type VolumeEvents struct {
	compute      *Service
	volumes      migratedVolumes
	sender       ActionRequest
	newRequestID func() string
}

type migratedVolumes interface {
	Lookup(projectID, volumeID string) (volumedomain.Volume, error)
}

func NewVolumeEvents(
	compute *Service, volumes migratedVolumes, sender ActionRequest, newRequestID func() string,
) *VolumeEvents {
	return &VolumeEvents{compute: compute, volumes: volumes, sender: sender, newRequestID: newRequestID}
}

func (e *VolumeEvents) VolumeExtended(volumeID string, serverIDs []string) {
	request := e.sender
	request.RequestID = e.newRequestID()
	events := make([]ExternalEvent, len(serverIDs))
	for i, serverID := range serverIDs {
		events[i] = ExternalEvent{ServerID: serverID, Name: EventVolumeExtended, Tag: &volumeID}
	}
	e.compute.DeliverExternalEvents(request, events)
}

// SwapMigratedVolume swaps the volume of every attached server for the
// destination of a Block Storage migration. Nova checks the servers and the
// attachments before it records the action.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5507-L5581
func (e *VolumeEvents) SwapMigratedVolume(volume volumedomain.Volume, luks bool) bool {
	e.compute.mu.Lock()
	defer e.compute.mu.Unlock()
	// Servers can have given the volume back since the caller read it.
	volume, err := e.volumes.Lookup(volume.ProjectID, volume.ID)
	if err != nil || len(volume.Attachments) > 1 && readWriteAttachments(volume) > 1 {
		return false
	}
	for _, attachment := range volume.Attachments {
		request := e.sender
		request.RequestID = e.newRequestID()
		if !e.compute.swapMigrated(request, attachment.ServerID, luks) {
			return false
		}
	}
	return true
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L2481-L2495
func (s *Service) swapMigrated(request ActionRequest, serverID string, luks bool) bool {
	record, ok := s.servers[serverID]
	if !ok || checkIdleServerState(ErrServerAttachmentState, "swap_volume", record.server, swapStates) != nil {
		return false
	}
	s.recordAction(record, request, computedomain.ActionSwapVolume)
	failure := ""
	switch {
	case luks:
		failure = "NotImplementedError"
		s.recordFault(record, computedomain.Fault{
			Code: http.StatusInternalServerError, Message: failure, Exception: failure,
		})
	case record.guestGone:
		failure = guestNotFound(record.server)
	}
	if failure != "" {
		setEvents(record, failure, actionEventNames[computedomain.ActionSwapVolume]...)
	}
	return failure == ""
}
