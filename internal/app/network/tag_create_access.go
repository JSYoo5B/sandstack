package network

import "slices"

// AddResourceTagsWithAccess preserves parent visibility and ownership checks
// before applying the bounded project-role gate for client tag creation.
func (s *Service) AddResourceTagsWithAccess(
	projectID string, kind TagResource, id string, tags []string, access TagWriteAccess,
	ifMatch ...*RevisionMatch,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	resource, err := s.writableTagsWithAccess(projectID, kind, id, access)
	if err != nil {
		return err
	}
	requested := normalizeTags(tags)
	if len(requested) > MaxResourceTags {
		return ErrTagLimitExceeded
	}
	combined := append(slices.Clone(resource.tags), requested...)
	combined = normalizeTags(combined)
	if !slices.Equal(normalizeTags(resource.tags), combined) {
		if err := refuseRevision(ifMatch); err != nil {
			return err
		}
	}
	resource.store(combined)
	return nil
}
