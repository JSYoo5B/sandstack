package network

import "slices"

type TagCreateAccess struct {
	Member bool
	Admin  bool
	Advsvc bool
}

// AddResourceTagsWithAccess preserves parent visibility and ownership checks
// before applying the bounded project-role gate for client tag creation.
func (s *Service) AddResourceTagsWithAccess(
	projectID string, kind TagResource, id string, tags []string, access TagCreateAccess,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	resource, err := s.writableTags(projectID, kind, id)
	if err != nil {
		return err
	}
	if !access.Member && !access.Admin && !(kind == TagPort && access.Advsvc) {
		return ErrTagResourceForbidden
	}
	requested := normalizeTags(tags)
	if len(requested) > MaxResourceTags {
		return ErrTagLimitExceeded
	}
	combined := append(slices.Clone(resource.tags), requested...)
	resource.store(normalizeTags(combined))
	return nil
}
