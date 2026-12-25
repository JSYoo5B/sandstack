package volume

import domain "github.com/JSYoo5B/sandstack/internal/domain/volume"

// renewMigratedAttachmentsLocked gives a migrated volume the attachments that
// Nova made for the destination volume of the migration.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5561-L5564
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L2652-L2658
func (s *Service) renewMigratedAttachmentsLocked(volume domain.Volume, failed bool) domain.Volume {
	if failed {
		return volume
	}
	for _, attachment := range volume.Attachments {
		if !attachment.Compute() {
			continue
		}
		renewed, err := s.replaceAttachmentLocked(volume, attachment, attachment.Status)
		if err != nil {
			return volume
		}
		volume = renewed
	}
	return volume
}
