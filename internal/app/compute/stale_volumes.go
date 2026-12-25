package compute

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

// dropStaleVolumes makes Nova and Cinder agree on the volumes of a server, as
// every reboot does before it looks for the guest. The server forgets the
// attachments that Cinder no longer has, and Cinder deletes those that Nova
// does not know. Nova lists only the attachments of the caller's project.
//
// The mapping of a lost root volume stays, because Nova takes a server without
// an image for a volume-backed one also when it has no root mapping.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4369-L4426
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4442-L4459
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L270-L279
func (s *Service) dropStaleVolumes(record *serverRecord, request ActionRequest) {
	if s.attachments == nil {
		return
	}
	lost := s.attachments.DropStaleAttachments(request.actorProject(), record.server.ID)
	record.server.AttachedVolumes = slices.DeleteFunc(slices.Clone(record.server.AttachedVolumes),
		func(mapping domain.AttachedVolume) bool { return slices.Contains(lost, mapping.VolumeID) })
	record.retained = nil
}
