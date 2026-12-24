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
		quota = domain.DefaultQuota()
		s.quotas[projectID] = quota
	}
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
		used = countOwned(s.l7Policies, func(p *domain.L7Policy) string { return p.ProjectID }, projectID)
	case l7RuleResource:
		limit = quota.L7Rule
		used = countOwned(s.l7Rules, func(r *domain.L7Rule) string { return r.ProjectID }, projectID)
	}
	if limit != domain.Unlimited && used+count > limit {
		return overQuota(resource)
	}
	return nil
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
		quota = domain.DefaultQuota()
	}
	return ProjectQuota{ProjectID: projectID, Quota: quota}, nil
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
		quota = domain.DefaultQuota()
	}
	set(&quota.LoadBalancer, update.LoadBalancer)
	set(&quota.Listener, update.Listener)
	set(&quota.Pool, update.Pool)
	set(&quota.Member, update.Member)
	set(&quota.HealthMonitor, update.HealthMonitor)
	set(&quota.L7Policy, update.L7Policy)
	set(&quota.L7Rule, update.L7Rule)
	s.quotas[projectID] = quota
	return ProjectQuota{ProjectID: projectID, Quota: quota}, nil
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
	s.quotas[projectID] = domain.DefaultQuota()
	return nil
}

// CheckProviders reports whether the caller may list the providers.
func (s *Service) CheckProviders(caller Credentials) error {
	return s.policy.authorize(caller, providerPolicy+actionGetAll, caller.ProjectID)
}
