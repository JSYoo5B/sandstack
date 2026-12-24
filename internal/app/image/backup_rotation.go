package image

import (
	"cmp"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// RotateBackups deletes the oldest of the server's backup images of a type that
// the caller lists until at most keep remain, and skips an image that it cannot
// delete.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4745-L4791
func (s *Service) RotateBackups(projectID string, admin bool, serverID, backupType string, keep int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	caller := viewer{projectID: projectID, admin: admin}
	var backups []domain.Image
	for _, image := range s.images {
		properties := image.Properties
		if s.listed(caller, image, ListFilter{}) && properties["image_type"] == "backup" &&
			properties["backup_type"] == backupType && properties["instance_uuid"] == serverID {
			backups = append(backups, image)
		}
	}
	slices.SortFunc(backups, func(a, b domain.Image) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	for _, image := range backups[:max(len(backups)-keep, 0)] {
		if admin || image.ProjectID == projectID {
			_ = s.remove(image)
		}
	}
}
