package network

import "slices"

type TagWriteAccess struct {
	Member bool
	Admin  bool
	Advsvc bool
}

// The caller holds the service write lock. Parent lookup always precedes role
// checks, while counts, missing tags and idempotent writes follow authorization.
func (s *Service) writableTagsWithAccess(
	projectID string, kind TagResource, id string, access TagWriteAccess,
) (taggedResource, error) {
	resource, err := s.writableTags(projectID, kind, id)
	if err != nil {
		return taggedResource{}, err
	}
	if !access.Member && !access.Admin && !(kind == TagPort && access.Advsvc) {
		return taggedResource{}, ErrTagResourceForbidden
	}
	return resource, nil
}

func (s *Service) ReplaceResourceTagsWithAccess(
	projectID string, kind TagResource, id string, tags []string, access TagWriteAccess, ifMatch ...*RevisionMatch,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, err := s.writableTagsWithAccess(projectID, kind, id, access)
	if err != nil {
		return err
	}
	return storeTags(resource, tags, ifMatch)
}

func (s *Service) AddResourceTagWithAccess(
	projectID string, kind TagResource, id, tag string, access TagWriteAccess, ifMatch ...*RevisionMatch,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, err := s.writableTagsWithAccess(projectID, kind, id, access)
	if err != nil {
		return err
	}
	return storeTags(resource, append(slices.Clone(resource.tags), tag), ifMatch)
}

func (s *Service) RemoveResourceTagWithAccess(
	projectID string, kind TagResource, id, tag string, access TagWriteAccess, ifMatch ...*RevisionMatch,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, err := s.writableTagsWithAccess(projectID, kind, id, access)
	if err != nil {
		return err
	}
	if !slices.Contains(resource.tags, tag) {
		return ErrTagNotFound
	}
	if err := refuseRevision(ifMatch); err != nil {
		return err
	}
	remaining := slices.DeleteFunc(slices.Clone(resource.tags), func(existing string) bool { return existing == tag })
	resource.store(normalizeTags(remaining))
	return nil
}

func (s *Service) ClearResourceTagsWithAccess(
	projectID string, kind TagResource, id string, access TagWriteAccess, ifMatch ...*RevisionMatch,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, err := s.writableTagsWithAccess(projectID, kind, id, access)
	if err != nil {
		return err
	}
	return storeTags(resource, nil, ifMatch)
}
