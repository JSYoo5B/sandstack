package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type TagReadAccess struct {
	Reader bool
	Admin  bool
	Advsvc bool
	// ForeignScope names the scope of a token that is not limited to a project.
	ForeignScope string
}

// TagScopeError refuses a token whose scope the tag rules do not accept,
// whatever its roles are.
type TagScopeError struct{ Scope string }

func (e *TagScopeError) Error() string {
	return "tag reads do not accept a token with " + e.Scope + " scope"
}

func advsvcTagResource(kind TagResource) bool { return kind == TagNetwork || kind == TagPort }

// The caller holds the service read lock. Existing parent visibility is checked
// before the role gate; shared exceptions do not grant new visibility.
func (s *Service) readableTagsWithAccess(
	projectID string, kind TagResource, id string, access TagReadAccess,
) (taggedResource, error) {
	if _, ok := s.taggedResource(projectID, kind, id); ok && access.ForeignScope != "" {
		return taggedResource{}, &TagScopeError{Scope: access.ForeignScope}
	}
	resource, err := s.readableTags(projectID, kind, id, access.Admin || access.Advsvc && advsvcTagResource(kind))
	if access.Reader && errors.Is(err, ErrTagResourceForbidden) {
		if hidden, _ := s.taggedResource(projectID, kind, id); hidden.hidden {
			err = &TagResourceHiddenError{ID: id}
		}
	}
	if err != nil {
		return taggedResource{}, err
	}
	if access.Admin {
		return resource, nil
	}
	allowed := false
	switch kind {
	case TagNetwork:
		allowed = access.Advsvc || access.Reader && resource.owned || s.networkSharedWith(id, projectID)
	case TagSubnet:
		networkID := s.subnets[id].NetworkID
		ownerOfEither := resource.owned || s.networks[networkID].ProjectID == projectID
		allowed = access.Reader && ownerOfEither || s.networkSharedWith(networkID, projectID)
	case TagPort:
		allowed = access.Reader || access.Advsvc
	case TagSecurityGroup:
		allowed = access.Reader || s.securityGroupSharedWith(id, projectID)
	case TagSubnetPool:
		allowed = access.Reader || s.objectSharedWith(domain.RBACObjectSubnetPool, id, projectID)
	case TagQoSPolicy:
		allowed = access.Reader || s.qosPolicySharedWith(id, projectID)
	default:
		allowed = access.Reader
	}
	if !allowed {
		return taggedResource{}, ErrTagResourceForbidden
	}
	return resource, nil
}

func (s *Service) ResourceTagsWithAccess(
	projectID string, kind TagResource, id string, access TagReadAccess,
) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	resource, err := s.readableTagsWithAccess(projectID, kind, id, access)
	if err != nil {
		return nil, err
	}
	return slices.Clone(resource.tags), nil
}

func (s *Service) CheckResourceTagWithAccess(
	projectID string, kind TagResource, id, tag string, access TagReadAccess,
) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	resource, err := s.readableTagsWithAccess(projectID, kind, id, access)
	if err != nil {
		return err
	}
	if !slices.Contains(resource.tags, tag) {
		return ErrTagNotFound
	}
	return nil
}
