package network

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

var ErrProjectQuotaNotFound = errors.New("project quota not found")

var QuotaResources = []string{
	"network", "subnet", "subnetpool", "port", "router", "router_route", "floatingip",
	"security_group", "security_group_rule", "rbac_policy", "trunk",
}

type QuotaLimit struct {
	Resource string
	Limit    int
}

type QuotaBelowUsageError struct {
	QuotaLimit
	Used int
}

func (e *QuotaBelowUsageError) Error() string {
	return fmt.Sprintf("Quota limit %d for %s must be greater than or equal to already used %d",
		e.Limit, e.Resource, e.Used)
}

type ProjectQuota struct {
	ProjectID string
	Limits    QuotaSet
}

func (q QuotaSet) Value(resource string) int {
	switch resource {
	case "network":
		return q.Network
	case "subnet":
		return q.Subnet
	case "subnetpool":
		return q.SubnetPool
	case "port":
		return q.Port
	case "router":
		return q.Router
	case "router_route":
		return q.RouterRoute
	case "floatingip":
		return q.FloatingIP
	case "security_group":
		return q.SecurityGroup
	case "security_group_rule":
		return q.SecurityGroupRule
	case "rbac_policy":
		return q.RBACPolicy
	case "trunk":
		return q.Trunk
	}
	return 0
}

func (s *Service) quotaOverridesLocked() map[string]map[string]int {
	return map[string]map[string]int{
		"network":             s.networkQuotaLimits,
		"subnet":              s.subnetQuotaLimits,
		"subnetpool":          s.subnetPoolQuotaLimits,
		"port":                s.portQuotaLimits,
		"router":              s.routerQuotaLimits,
		"router_route":        s.routerRouteQuotaLimits,
		"floatingip":          s.floatingIPQuotaLimits,
		"security_group":      s.securityGroupQuotaLimits,
		"security_group_rule": s.securityGroupRuleQuotaLimits,
		"rbac_policy":         s.rbacPolicyQuotaLimits,
		"trunk":               s.trunkQuotaLimits,
	}
}

func (s *Service) ListProjectQuotas() []ProjectQuota {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var projects []string
	for _, overrides := range s.quotaOverridesLocked() {
		for projectID := range overrides {
			if !slices.Contains(projects, projectID) {
				projects = append(projects, projectID)
			}
		}
	}
	slices.Sort(projects)
	quotas := make([]ProjectQuota, 0, len(projects))
	for _, projectID := range projects {
		quotas = append(quotas, ProjectQuota{ProjectID: projectID, Limits: s.quotaLocked(projectID)})
	}
	return quotas
}

func (s *Service) UpdateProjectQuota(projectID string, limits []QuotaLimit, force bool) (QuotaSet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	overrides := s.quotaOverridesLocked()
	for _, limit := range limits {
		if _, known := overrides[limit.Resource]; !known || limit.Limit < unlimitedQuota || limit.Limit > math.MaxInt32 {
			return QuotaSet{}, fmt.Errorf("invalid %s quota %d", limit.Resource, limit.Limit)
		}
	}
	if !force {
		used := s.quotaUsageLocked(projectID)
		for _, limit := range limits {
			if limit.Limit == unlimitedQuota {
				continue
			}
			if usage := used.Value(limit.Resource); usage > limit.Limit {
				return QuotaSet{}, &QuotaBelowUsageError{QuotaLimit: limit, Used: usage}
			}
		}
	}
	for _, limit := range limits {
		overrides[limit.Resource][projectID] = limit.Limit
	}
	return s.quotaLocked(projectID), nil
}

func (s *Service) DeleteProjectQuota(projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	deleted := false
	for _, overrides := range s.quotaOverridesLocked() {
		if _, exists := overrides[projectID]; exists {
			delete(overrides, projectID)
			deleted = true
		}
	}
	if !deleted {
		return ErrProjectQuotaNotFound
	}
	return nil
}
