package volume

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// RequestSource tells who asks to remove an attachment. Cinder lets a request
// with a service token remove one that Nova still uses.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L2591-L2664
type RequestSource int

const (
	UserRequest RequestSource = iota
	ServiceRequest
)

func fromService(sources []RequestSource) bool {
	return slices.Contains(sources, ServiceRequest)
}

// AmbiguousDetachError is the refusal of Cinder's volume manager, which only a
// service request reaches.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L1530-L1541
type AmbiguousDetachError struct{ Forced bool }

func (e AmbiguousDetachError) Error() string {
	action := "detaching"
	if e.Forced {
		action = "force detaching"
	}
	return "Error " + action + " volume - InvalidVolume: Invalid volume: " +
		"Detach volume failed: More than one attachment, but no attachment_id provided."
}

// detachForServiceLocked detaches a volume without asking Nova. An attachment
// that does not exist only settles the volume's status.
func (s *Service) detachForServiceLocked(volume domain.Volume, attachmentID string, forced bool) error {
	if attachmentID == "" {
		switch len(volume.Attachments) {
		case 0:
			s.updateState(volume, domain.StateAvailable)
			return nil
		case 1:
			attachmentID = volume.Attachments[0].ID
		default:
			return AmbiguousDetachError{Forced: forced}
		}
	}
	if _, ok := volume.FindAttachment(attachmentID); !ok {
		if _, exists := s.attachmentVolumes[attachmentID]; exists {
			return ErrMismatchedAttachment
		}
	}
	s.removeUsedAttachmentLocked(volume, attachmentID)
	return nil
}

// removeUsedAttachmentLocked removes an attachment that Nova may still list on
// its server.
func (s *Service) removeUsedAttachmentLocked(volume domain.Volume, attachmentID string) {
	if attachment, ok := volume.FindAttachment(attachmentID); ok && connectedToServer(attachment) {
		s.forgetOrphanLocked(attachment.ServerID, volume.ID)
		s.orphaned = append(s.orphaned, guestView(attachment))
	}
	s.removeAttachment(volume, attachmentID)
}
