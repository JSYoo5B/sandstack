package network

import (
	"errors"
	"slices"
)

type TagWriteAccess struct {
	Member  bool
	Manager bool
	Admin   bool
	Advsvc  bool
}

// The caller holds the service write lock. Parent lookup always precedes role
// checks, while counts, missing tags and idempotent writes follow authorization.
func (s *Service) writableTagsWithAccess(
	projectID string, kind TagResource, id string, access TagWriteAccess,
) (taggedResource, error) {
	resource, err := s.writableTags(projectID, kind, id, access.Admin || access.Advsvc && kind == TagPort)
	if access.Member && errors.Is(err, ErrTagResourceForbidden) {
		if hidden, _ := s.taggedResource(projectID, kind, id); hidden.hidden {
			err = &TagResourceHiddenError{ID: id}
		}
	}
	if err != nil {
		return taggedResource{}, err
	}
	if !access.Member && !access.Admin && !(kind == TagPort && access.Advsvc) {
		return taggedResource{}, ErrTagResourceForbidden
	}
	if kind == TagQoSPolicy && !access.Manager && !access.Admin {
		return taggedResource{}, ErrTagResourceForbidden
	}
	return resource, nil
}

func (s *Service) removableTagsWithAccess(
	projectID string, kind TagResource, id string, access TagWriteAccess,
) (taggedResource, error) {
	if resource, ok := s.taggedResource(projectID, kind, id); ok && resource.removable && access.Member {
		return resource, nil
	}
	return s.writableTagsWithAccess(projectID, kind, id, access)
}

func (s *Service) ReplaceResourceTagsWithAccess(
	projectID string, kind TagResource, id string, tags []string, access TagWriteAccess,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, err := s.writableTagsWithAccess(projectID, kind, id, access)
	if err != nil {
		return err
	}
	return storeTags(resource, tags)
}

func (s *Service) AddResourceTagWithAccess(
	projectID string, kind TagResource, id, tag string, access TagWriteAccess,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, err := s.writableTagsWithAccess(projectID, kind, id, access)
	if err != nil {
		return err
	}
	return storeTags(resource, append(slices.Clone(resource.tags), tag))
}

func (s *Service) RemoveResourceTagWithAccess(
	projectID string, kind TagResource, id, tag string, access TagWriteAccess,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, err := s.removableTagsWithAccess(projectID, kind, id, access)
	if err != nil {
		return err
	}
	if !slices.Contains(resource.tags, tag) {
		return ErrTagNotFound
	}
	remaining := slices.DeleteFunc(slices.Clone(resource.tags), func(existing string) bool { return existing == tag })
	resource.store(normalizeTags(remaining))
	return nil
}

func (s *Service) ClearResourceTagsWithAccess(
	projectID string, kind TagResource, id string, access TagWriteAccess,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	resource, err := s.removableTagsWithAccess(projectID, kind, id, access)
	if err != nil {
		return err
	}
	return storeTags(resource, nil)
}
