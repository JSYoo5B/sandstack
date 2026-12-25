package compute

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	ErrServerGroupNotFound     = errors.New("server group not found")
	ErrServerGroupQuota        = errors.New("Quota exceeded, too many server groups.")
	ErrServerGroupMemberQuota  = errors.New("Quota exceeded, too many servers in group")
	ErrServerGroupIDGeneration = errors.New("server group ID generation failed")
	ErrServerGroupRules        = errors.New("Only anti-affinity policy supports rules.")
)

type ServerGroups struct {
	compute *Service
	newID   func() string
}

func NewServerGroups(compute *Service, newID func() string) *ServerGroups {
	return &ServerGroups{compute: compute, newID: newID}
}

func (g *ServerGroups) Create(
	request ActionRequest, name, policy string, maxServerPerHost *int,
) (domain.ServerGroup, error) {
	g.compute.mu.Lock()
	defer g.compute.mu.Unlock()

	if !g.compute.serverGroupQuotaAllows(request) {
		return domain.ServerGroup{}, ErrServerGroupQuota
	}
	if maxServerPerHost != nil && policy != domain.PolicyAntiAffinity {
		return domain.ServerGroup{}, ErrServerGroupRules
	}
	id, err := g.allocateID()
	if err != nil {
		return domain.ServerGroup{}, err
	}
	group := &domain.ServerGroup{
		ID: id, Name: name, ProjectID: request.ProjectID, UserID: request.UserID, Policy: policy,
		MaxServerPerHost: cloneInt(maxServerPerHost),
	}
	g.compute.groups = append(g.compute.groups, group)
	return cloneServerGroup(group), nil
}

func (g *ServerGroups) allocateID() (string, error) {
	for range 8 {
		id := g.newID()
		if id != "" && !slices.ContainsFunc(g.compute.groups, func(group *domain.ServerGroup) bool {
			return group.ID == id
		}) {
			return id, nil
		}
	}
	return "", ErrServerGroupIDGeneration
}

func (g *ServerGroups) List(projectID string) []domain.ServerGroup {
	return g.list(func(group domain.ServerGroup) bool { return group.ProjectID == projectID })
}

func (g *ServerGroups) ListAll() []domain.ServerGroup {
	return g.list(func(domain.ServerGroup) bool { return true })
}

func (g *ServerGroups) list(selected func(domain.ServerGroup) bool) []domain.ServerGroup {
	g.compute.mu.RLock()
	defer g.compute.mu.RUnlock()

	var groups []domain.ServerGroup
	for _, group := range g.compute.groups {
		if selected(*group) {
			groups = append(groups, g.compute.shownGroup(group))
		}
	}
	return groups
}

func (g *ServerGroups) Owner(groupID string) (string, bool) {
	g.compute.mu.RLock()
	defer g.compute.mu.RUnlock()

	for _, group := range g.compute.groups {
		if group.ID == groupID {
			return group.ProjectID, true
		}
	}
	return "", false
}

func (g *ServerGroups) Get(projectID, groupID string) (domain.ServerGroup, error) {
	g.compute.mu.RLock()
	defer g.compute.mu.RUnlock()

	group, ok := g.compute.findGroup(projectID, groupID)
	if !ok {
		return domain.ServerGroup{}, ErrServerGroupNotFound
	}
	return g.compute.shownGroup(group), nil
}

func (g *ServerGroups) Delete(projectID, groupID string) error {
	g.compute.mu.Lock()
	defer g.compute.mu.Unlock()

	if _, ok := g.compute.findGroup(projectID, groupID); !ok {
		return ErrServerGroupNotFound
	}
	g.compute.groups = slices.DeleteFunc(g.compute.groups, func(group *domain.ServerGroup) bool {
		return group.ID == groupID
	})
	return nil
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_groups.py#L222-L231
func (s *Service) serverGroupQuotaAllows(request ActionRequest) bool {
	resources := []string{QuotaServerGroups}
	delta := map[string]int{QuotaServerGroups: 1}
	over := s.quotas.checkProjectAndUser(request.ProjectID, request.UserID, resources,
		addDeltas(s.quotaUsage(request.ProjectID, ""), delta, resources),
		addDeltas(s.quotaUsage(request.ProjectID, request.UserID), delta, resources))
	return len(over.resources) == 0
}

func (s *Service) findGroup(projectID, groupID string) (*domain.ServerGroup, bool) {
	for _, group := range s.groups {
		if group.ID == groupID && group.ProjectID == projectID {
			return group, true
		}
	}
	return nil, false
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/objects/instance_group.py#L42-L50
func (s *Service) requestableGroup(request ActionRequest, groupID string) (*domain.ServerGroup, bool) {
	group, ok := s.groupByID(groupID)
	return group, ok && (request.Admin || group.ProjectID == request.ProjectID)
}

func (s *Service) groupByID(groupID string) (*domain.ServerGroup, bool) {
	for _, group := range s.groups {
		if group.ID == groupID {
			return group, true
		}
	}
	return nil, false
}

func (s *Servers) requestedGroup(request ActionRequest, groupID string) error {
	if groupID == "" {
		return nil
	}
	s.compute.mu.RLock()
	defer s.compute.mu.RUnlock()

	if _, ok := s.compute.requestableGroup(request, groupID); !ok {
		return createError(ErrServerGroupNotFound, "Instance group %s could not be found.", groupID)
	}
	return nil
}

func (s *Servers) checkGroupMemberQuota(request ActionRequest, groupID string, arriving int) error {
	if groupID == "" {
		return nil
	}
	s.compute.mu.RLock()
	defer s.compute.mu.RUnlock()

	group, ok := s.compute.requestableGroup(request, groupID)
	if !ok {
		return createError(ErrServerGroupNotFound, "Instance group %s could not be found.", groupID)
	}
	count := 0
	for _, member := range group.Members {
		if record, ok := s.compute.servers[member]; ok && !record.softDeleted() && record.server.UserID == request.UserID {
			count++
		}
	}
	limit := min(s.compute.quotas.projectLimit(request.ProjectID, QuotaServerGroupMembers),
		s.compute.quotas.userLimit(request.ProjectID, request.UserID, QuotaServerGroupMembers))
	if !quotaAllows(limit, count+arriving) {
		return createError(ErrServerGroupMemberQuota, "Quota exceeded, too many servers in group")
	}
	return nil
}

func (s *Service) groupHostTaken(groupID, serverID string) bool {
	return s.groupHostExceeded(groupID, serverID, 1)
}

func (s *Service) groupHostExceeded(groupID, serverID string, arriving int) bool {
	group, ok := s.groupByID(groupID)
	if !ok || group.Policy != domain.PolicyAntiAffinity {
		return false
	}
	limit := 1
	if group.MaxServerPerHost != nil {
		limit = *group.MaxServerPerHost
	}
	placed := 0
	for _, member := range group.Members {
		if record, ok := s.servers[member]; ok && member != serverID && record.server.Placed && !record.softDeleted() {
			placed++
		}
	}
	return placed+arriving > limit
}

const groupViolationMessage = "Anti-affinity instance group policy was violated"

// violatesGroup applies the check of the compute host, which a forced server
// meets first, because the scheduler runs no filter for it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L1863-L1945
func (s *Service) violatesGroup(groupID string, arriving int) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.groupHostExceeded(groupID, "", arriving)
}

func (s *Service) memberGroupID(serverID string) (string, bool) {
	for _, group := range s.groups {
		if slices.Contains(group.Members, serverID) {
			return group.ID, true
		}
	}
	return "", false
}

func (s *Service) joinGroup(groupID, serverID string) {
	if group, ok := s.groupByID(groupID); ok {
		group.Members = append(group.Members, serverID)
	}
}

func (s *Service) leaveGroups(serverID string) {
	for _, group := range s.groups {
		group.Members = slices.DeleteFunc(group.Members, func(member string) bool { return member == serverID })
	}
}

// shownGroup leaves soft-deleted servers out of the group's members.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/server_groups.py#L44-L75
func (s *Service) shownGroup(group *domain.ServerGroup) domain.ServerGroup {
	shown := cloneServerGroup(group)
	shown.Members = slices.DeleteFunc(shown.Members, func(member string) bool {
		record, ok := s.servers[member]
		return ok && record.softDeleted()
	})
	return shown
}

func cloneServerGroup(group *domain.ServerGroup) domain.ServerGroup {
	clone := *group
	clone.Members = slices.Clone(group.Members)
	clone.MaxServerPerHost = cloneInt(group.MaxServerPerHost)
	if clone.Members == nil {
		clone.Members = []string{}
	}
	return clone
}

func cloneInt(value *int) *int {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
