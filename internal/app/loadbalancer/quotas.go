package loadbalancer

import (
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/loadbalancer"
)

type ProjectQuota struct {
	ProjectID string
	domain.Quota
}

// QuotaUpdate changes limits; nil leaves a limit alone.
type QuotaUpdate struct {
	LoadBalancer  *int
	Listener      *int
	Pool          *int
	Member        *int
	HealthMonitor *int
	L7Policy      *int
	L7Rule        *int
}

// checkQuota refuses count more resources than the project's limit leaves. As
// in Octavia, the first check gives the project a quota record.
func (s *Service) checkQuota(projectID, resource string, count int) error {
	if count == 0 {
		return nil
	}
	quota, found := s.quotas[projectID]
	if !found {
		quota = domain.UnsetQuota()
		s.quotas[projectID] = quota
	}
	quota = quota.Effective()
	var limit, used int
	switch resource {
	case balancerResource:
		limit = quota.LoadBalancer
		used = countOwned(s.balancers, func(b *domain.LoadBalancer) string { return b.ProjectID }, projectID)
	case listenerResource:
		limit = quota.Listener
		used = countOwned(s.listeners, func(l *domain.Listener) string { return l.ProjectID }, projectID)
	case poolResource:
		limit = quota.Pool
		used = countOwned(s.pools, func(p *domain.Pool) string { return p.ProjectID }, projectID)
	case memberResource:
		limit = quota.Member
		used = countOwned(s.members, func(m *domain.Member) string { return m.ProjectID }, projectID)
	case monitorResource:
		limit = quota.HealthMonitor
		used = countOwned(s.monitors, func(m *domain.HealthMonitor) string { return m.ProjectID }, projectID)
	case l7PolicyResource:
		limit = quota.L7Policy
		used = s.l7InUse(projectID).policies
	case l7RuleResource:
		limit = quota.L7Rule
		used = s.l7InUse(projectID).rules
	}
	if limit != domain.Unlimited && used+count > limit {
		return overQuota(resource)
	}
	return nil
}

// l7Usage counts the policies and rules of a project as Octavia does, which is
// not always how many there are. Only requests for a single one add to it, and
// only its own deletion takes it away. What a whole tree creates, and what goes
// with a deleted parent, leaves the count as it is.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/repositories.py#L587-L630
type l7Usage struct{ policies, rules int }

// l7InUse counts the resources themselves while the project's count is zero.
func (s *Service) l7InUse(projectID string) l7Usage {
	usage := s.l7Usage[projectID]
	if usage.policies == 0 {
		usage.policies = countOwned(s.l7Policies, func(p *domain.L7Policy) string { return p.ProjectID }, projectID)
	}
	if usage.rules == 0 {
		usage.rules = countOwned(s.l7Rules, func(r *domain.L7Rule) string { return r.ProjectID }, projectID)
	}
	return usage
}

func (s *Service) occupyL7Policy(projectID string) {
	usage := s.l7Usage[projectID]
	usage.policies = s.l7InUse(projectID).policies + 1
	s.l7Usage[projectID] = usage
}

func (s *Service) occupyL7Rule(projectID string) {
	usage := s.l7Usage[projectID]
	usage.rules = s.l7InUse(projectID).rules + 1
	s.l7Usage[projectID] = usage
}

func (s *Service) releaseL7(projectID string, released l7Usage) {
	usage := s.l7Usage[projectID]
	s.l7Usage[projectID] = l7Usage{
		policies: max(0, usage.policies-released.policies), rules: max(0, usage.rules-released.rules),
	}
}

func countOwned[T any](items map[string]*T, owner func(*T) string, projectID string) int {
	count := 0
	for _, item := range items {
		if owner(item) == projectID {
			count++
		}
	}
	return count
}

// ListQuotas returns the stored records, in which limits can be unset.
func (s *Service) ListQuotas(caller Credentials, projectID string) ([]ProjectQuota, error) {
	scope, err := s.policy.listScope(caller, quotaPolicy, projectID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	quotas := []ProjectQuota{}
	for _, id := range slices.Sorted(maps.Keys(s.quotas)) {
		if scope == "" || scope == id {
			quotas = append(quotas, ProjectQuota{ProjectID: id, Quota: s.quotas[id]})
		}
	}
	return quotas, nil
}

func (s *Service) GetQuota(caller Credentials, projectID string) (ProjectQuota, error) {
	if err := s.policy.authorize(caller, quotaPolicy+actionGetOne, projectID); err != nil {
		return ProjectQuota{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	quota, found := s.quotas[projectID]
	if !found {
		quota = domain.UnsetQuota()
	}
	return ProjectQuota{ProjectID: projectID, Quota: quota.Effective()}, nil
}

func (s *Service) DefaultQuota(caller Credentials, projectID string) (ProjectQuota, error) {
	if err := s.policy.authorize(caller, quotaPolicy+actionDefaults, projectID); err != nil {
		return ProjectQuota{}, err
	}
	return ProjectQuota{ProjectID: projectID, Quota: domain.DefaultQuota()}, nil
}

func (s *Service) UpdateQuota(caller Credentials, projectID string, update QuotaUpdate) (ProjectQuota, error) {
	if err := s.policy.authorize(caller, quotaPolicy+actionPut, projectID); err != nil {
		return ProjectQuota{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	quota, found := s.quotas[projectID]
	if !found {
		quota = domain.UnsetQuota()
	}
	set(&quota.LoadBalancer, update.LoadBalancer)
	set(&quota.Listener, update.Listener)
	set(&quota.Pool, update.Pool)
	set(&quota.Member, update.Member)
	set(&quota.HealthMonitor, update.HealthMonitor)
	set(&quota.L7Policy, update.L7Policy)
	set(&quota.L7Rule, update.L7Rule)
	s.quotas[projectID] = quota
	return ProjectQuota{ProjectID: projectID, Quota: quota.Effective()}, nil
}

// DeleteQuota returns a project to the default limits.
func (s *Service) DeleteQuota(caller Credentials, projectID string) error {
	if err := s.policy.authorize(caller, quotaPolicy+actionDelete, projectID); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, found := s.quotas[projectID]; !found {
		return notFound(quotaResource, projectID)
	}
	s.quotas[projectID] = domain.UnsetQuota()
	return nil
}
