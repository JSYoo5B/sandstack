package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

const MaxResourceTags = 50

var (
	ErrTagResourceNotFound  = errors.New("tagged resource not found")
	ErrTagResourceForbidden = errors.New("tagged resource is not accessible to the project")
	ErrTagNotFound          = errors.New("tag not found")
	ErrTagLimitExceeded     = errors.New("the number of tags exceeds the per-resource limit")
)

type TagResource int

const (
	TagNetwork TagResource = iota
	TagSubnet
	TagPort
	TagRouter
	TagSecurityGroup
	TagFloatingIP
	TagSubnetPool
	TagTrunk
	TagQoSPolicy
)

// TagFilter selects resources by their tags. An empty condition is ignored.
type TagFilter struct {
	All    TagSet
	Any    TagSet
	NotAll TagSet
	NotAny TagSet
}

// TagSet holds the tags of one condition. A list compares every resource with
// it while the service is locked, and a request can name many tags.
type TagSet map[string]struct{}

func NewTagSet(tags ...string) TagSet {
	set := make(TagSet, len(tags))
	for _, tag := range tags {
		set[tag] = struct{}{}
	}
	return set
}

// found counts the tags of the set that a resource has.
func (t TagSet) found(tags []string) int {
	found := make(TagSet)
	for _, tag := range tags {
		if _, wanted := t[tag]; wanted {
			found[tag] = struct{}{}
		}
	}
	return len(found)
}

func (f TagFilter) matches(tags []string) bool {
	return (len(f.All) == 0 || f.All.found(tags) == len(f.All)) &&
		(len(f.Any) == 0 || f.Any.found(tags) > 0) &&
		(len(f.NotAll) == 0 || f.NotAll.found(tags) < len(f.NotAll)) &&
		(len(f.NotAny) == 0 || f.NotAny.found(tags) == 0)
}

type TagResourceHiddenError struct{ ID string }

func (e *TagResourceHiddenError) Error() string { return "tagged resource is hidden from the project" }

type taggedResource struct {
	tags      []string
	visible   bool
	owned     bool
	removable bool
	hidden    bool
	store     func([]string)
}

func (s *Service) taggedResource(projectID string, kind TagResource, id string) (taggedResource, bool) {
	switch kind {
	case TagNetwork:
		network, ok := s.networks[id]
		return taggedResource{
			tags:    network.Tags,
			visible: s.visibleNetwork(network, projectID),
			owned:   network.ProjectID == projectID,
			store: func(tags []string) {
				s.reviseTags(&network.StandardAttributes, network.Tags, tags)
				network.Tags = tags
				s.networks[id] = network
			},
		}, ok
	case TagSubnet:
		subnet, ok := s.subnets[id]
		visible := ok && s.visibleSubnet(subnet, projectID)
		return taggedResource{
			tags:    subnet.Tags,
			visible: visible,
			owned:   subnet.ProjectID == projectID,
			hidden:  !visible && s.networks[subnet.NetworkID].ProjectID == projectID,
			store: func(tags []string) {
				s.reviseTags(&subnet.StandardAttributes, subnet.Tags, tags)
				subnet.Tags = tags
				s.subnets[id] = subnet
			},
		}, ok
	case TagPort:
		port, ok := s.ports[id]
		networkOwned := s.networks[port.NetworkID].ProjectID == projectID
		return taggedResource{
			tags:      port.Tags,
			visible:   port.ProjectID == projectID || networkOwned,
			owned:     port.ProjectID == projectID,
			removable: networkOwned,
			store: func(tags []string) {
				s.reviseTags(&port.StandardAttributes, port.Tags, tags)
				port.Tags = tags
				s.ports[id] = port
			},
		}, ok
	case TagRouter:
		router, ok := s.routers[id]
		return taggedResource{
			tags:    router.Tags,
			visible: router.ProjectID == projectID,
			owned:   router.ProjectID == projectID,
			store: func(tags []string) {
				s.reviseTags(&router.StandardAttributes, router.Tags, tags)
				router.Tags = tags
				s.routers[id] = router
			},
		}, ok
	case TagSecurityGroup:
		group, ok := s.securityGroups[id]
		return taggedResource{
			tags:    group.Tags,
			visible: s.visibleSecurityGroup(group, projectID),
			owned:   group.ProjectID == projectID,
			store: func(tags []string) {
				s.reviseTags(&group.StandardAttributes, group.Tags, tags)
				group.Tags = tags
				s.securityGroups[id] = group
			},
		}, ok
	case TagFloatingIP:
		floatingIP, ok := s.floatingIPs[id]
		return taggedResource{
			tags:    floatingIP.Tags,
			visible: floatingIP.ProjectID == projectID,
			owned:   floatingIP.ProjectID == projectID,
			store: func(tags []string) {
				s.reviseTags(&floatingIP.StandardAttributes, floatingIP.Tags, tags)
				floatingIP.Tags = tags
				s.floatingIPs[id] = floatingIP
			},
		}, ok
	case TagSubnetPool:
		pool, ok := s.subnetPools[id]
		return taggedResource{
			tags:    pool.Tags,
			visible: s.visibleSubnetPool(pool, projectID),
			owned:   pool.ProjectID == projectID,
			store: func(tags []string) {
				s.reviseTags(&pool.StandardAttributes, pool.Tags, tags)
				pool.Tags = tags
				s.subnetPools[id] = pool
			},
		}, ok
	case TagTrunk:
		trunk, ok := s.trunks[id]
		return taggedResource{
			tags:    trunk.Tags,
			visible: trunk.ProjectID == projectID,
			owned:   trunk.ProjectID == projectID,
			store: func(tags []string) {
				s.reviseTags(&trunk.StandardAttributes, trunk.Tags, tags)
				trunk.Tags = tags
				s.trunks[id] = trunk
			},
		}, ok
	case TagQoSPolicy:
		item, ok := s.qosPolicies[id]
		return taggedResource{
			tags:    item.Tags,
			visible: item.ProjectID == projectID || s.qosPolicySharedWith(id, projectID),
			owned:   item.ProjectID == projectID,
			store: func(tags []string) {
				s.reviseTags(&item.StandardAttributes, item.Tags, tags)
				item.Tags = tags
				s.qosPolicies[id] = item
			},
		}, ok
	}
	return taggedResource{}, false
}

func (s *Service) readableTags(projectID string, kind TagResource, id string, admin bool) (taggedResource, error) {
	resource, ok := s.taggedResource(projectID, kind, id)
	if ok && admin {
		return resource, nil
	}
	if !ok || ((kind == TagSecurityGroup || kind == TagSubnetPool) && !resource.visible) {
		return taggedResource{}, ErrTagResourceNotFound
	}
	if !resource.visible {
		return taggedResource{}, ErrTagResourceForbidden
	}
	return resource, nil
}

func (s *Service) writableTags(projectID string, kind TagResource, id string, admin bool) (taggedResource, error) {
	resource, ok := s.taggedResource(projectID, kind, id)
	if ok && admin {
		return resource, nil
	}
	if !ok || ((kind == TagSecurityGroup || kind == TagSubnetPool) && !resource.visible) {
		return taggedResource{}, ErrTagResourceNotFound
	}
	if !resource.owned {
		return taggedResource{}, ErrTagResourceForbidden
	}
	return resource, nil
}

// ResourceTags is the trusted reader path for internal callers and fixtures.
func (s *Service) ResourceTags(projectID string, kind TagResource, id string) ([]string, error) {
	return s.ResourceTagsWithAccess(projectID, kind, id, TagReadAccess{Reader: true})
}

// CheckResourceTag is the trusted reader path for internal callers and fixtures.
func (s *Service) CheckResourceTag(projectID string, kind TagResource, id, tag string) error {
	return s.CheckResourceTagWithAccess(projectID, kind, id, tag, TagReadAccess{Reader: true})
}

// ReplaceResourceTags is the trusted member path for internal callers and fixtures.
func (s *Service) ReplaceResourceTags(projectID string, kind TagResource, id string, tags []string) error {
	return s.ReplaceResourceTagsWithAccess(projectID, kind, id, tags, TagWriteAccess{Member: true})
}

// AddResourceTag is the trusted member path for internal callers and fixtures.
func (s *Service) AddResourceTag(projectID string, kind TagResource, id, tag string) error {
	return s.AddResourceTagWithAccess(projectID, kind, id, tag, TagWriteAccess{Member: true})
}

// AddResourceTags is the trusted member path used by internal callers and fixtures.
// Client routes use AddResourceTagsWithAccess with their authenticated role flags.
func (s *Service) AddResourceTags(projectID string, kind TagResource, id string, tags []string) error {
	return s.AddResourceTagsWithAccess(projectID, kind, id, tags, TagWriteAccess{Member: true})
}

// RemoveResourceTag is the trusted member path for internal callers and fixtures.
func (s *Service) RemoveResourceTag(projectID string, kind TagResource, id, tag string) error {
	return s.RemoveResourceTagWithAccess(projectID, kind, id, tag, TagWriteAccess{Member: true})
}

// ClearResourceTags is the trusted member path for internal callers and fixtures.
func (s *Service) ClearResourceTags(projectID string, kind TagResource, id string) error {
	return s.ClearResourceTagsWithAccess(projectID, kind, id, TagWriteAccess{Member: true})
}

func storeTags(resource taggedResource, tags []string) error {
	unique := normalizeTags(tags)
	if len(unique) > MaxResourceTags {
		return ErrTagLimitExceeded
	}
	resource.store(unique)
	return nil
}

func normalizeTags(tags []string) []string {
	unique := slices.Clone(tags)
	slices.Sort(unique)
	unique = slices.Compact(unique)
	if len(unique) == 0 {
		return nil
	}
	return unique
}

func (s *Service) reviseTags(attributes *domain.StandardAttributes, before, after []string) {
	if !slices.Equal(slices.Sorted(slices.Values(before)), slices.Sorted(slices.Values(after))) {
		s.revise(attributes)
	}
}
