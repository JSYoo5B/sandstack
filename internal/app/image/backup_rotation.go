package image

import (
	"cmp"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// RotateBackups deletes the server's oldest backup images of a type until at
// most keep remain, and stops at the first image that cannot be deleted.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L4745-L4785
func (s *Service) RotateBackups(projectID, serverID, backupType string, keep int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var backups []domain.Image
	for _, image := range s.images {
		properties := image.Properties
		if image.ProjectID == projectID && properties["image_type"] == "backup" &&
			properties["backup_type"] == backupType && properties["instance_uuid"] == serverID {
			backups = append(backups, image)
		}
	}
	slices.SortFunc(backups, func(a, b domain.Image) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	for _, image := range backups[:max(len(backups)-keep, 0)] {
		if err := s.remove(image); err != nil {
			return err
		}
	}
	return nil
}
