package compute

// AllowsImageMetadata reports whether the metadata item quota allows an
// image to carry that many properties.
//
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L282-L289
func (s *Service) AllowsImageMetadata(projectID, userID string, items int) bool {
	_, allowed := s.metadataQuotaUnlocked(projectID, userID, items)
	return items == 0 || allowed
}
