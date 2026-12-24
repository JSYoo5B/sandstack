package compute

import (
	"cmp"
	"errors"
	"net/http"
	"slices"

	appvolume "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
	volumedomain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// renewVolumes gives each volume of the server a new attachment, also when the
// server stays on its host. A resize, its revert and an offload do so, and a
// confirmation does not. Only the first two reconnect the volumes.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5672
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6402
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L6461-L6487
func (s *Service) renewVolumes(record *serverRecord, reconnect bool) error {
	if s.attachments == nil {
		return nil
	}
	serverID := record.server.ID
	mapped := record.attachments(
		s.attachments.ListAttachments(serverID), s.attachments.OrphanedAttachments(serverID)...)
	slices.SortStableFunc(mapped, func(a, b volumedomain.Attachment) int {
		return cmp.Compare(record.mappingOrder(a.VolumeID), record.mappingOrder(b.VolumeID))
	})
	return s.attachments.RenewAttachments(serverID, mapped, reconnect)
}

// mappingOrder is the position of a volume among the server's block device
// mappings, which Nova reads in the order it created them.
func (r *serverRecord) mappingOrder(volumeID string) int {
	if r.server.BootVolume != nil && r.server.BootVolume.VolumeID == volumeID {
		return -1
	}
	index := slices.IndexFunc(r.server.AttachedVolumes,
		func(mapping domain.AttachedVolume) bool { return mapping.VolumeID == volumeID })
	if index < 0 {
		return len(r.server.AttachedVolumes)
	}
	return index
}

func volumeRenewalFault(err error) domain.Fault {
	if missing := (appvolume.MissingVolumeError{}); errors.As(err, &missing) {
		return domain.Fault{Code: http.StatusNotFound, Message: missing.Error(), Exception: "VolumeNotFound"}
	}
	return domain.Fault{
		Code: http.StatusBadRequest, Message: (&VolumeInputError{Reason: err.Error()}).Error(),
		Exception: "InvalidInput",
	}
}
