package compute

import (
	"errors"
	"net/http"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// ErrGuestAgentDisabled refuses to freeze a guest without the QEMU guest agent.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3483-L3490
var ErrGuestAgentDisabled = errors.New("QEMU guest agent is not enabled")

// needsMissingAgent tells whether the image wants the guest frozen for a
// snapshot, but does not provide the agent that freezes it.
func needsMissingAgent(image domain.ImageMeta) bool {
	return boolFromString(image.Properties["os_require_quiesce"]) &&
		!boolFromString(image.Properties["hw_qemu_guest_agent"])
}

// failUnquiesced fails the snapshot of a guest that runs. A guest that is shut
// down is copied cold, without being frozen.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3264-L3276
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/libvirt/driver.py#L3558-L3568
func (s *Servers) failUnquiesced(record *serverRecord, imageID string, image domain.ImageMeta) bool {
	server := &record.server
	if _, power, _ := ServerStates(*server); power == domain.PowerShutdown || !needsMissingAgent(image) {
		return false
	}
	s.compute.finishImageAction(record, &domain.Fault{
		Code: http.StatusBadRequest, Message: ErrGuestAgentDisabled.Error(),
	})
	s.discardImage(record, imageID)
	return true
}
