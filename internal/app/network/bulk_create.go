package network

import (
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

type BulkItemError struct {
	Index int
	Err   error
}

func (e *BulkItemError) Error() string { return e.Err.Error() }
func (e *BulkItemError) Unwrap() error { return e.Err }

type NetworkBulkItem struct {
	ProjectID string
	Request   NetworkCreate
}

type SubnetBulkItem struct {
	ProjectID string
	NetworkID string
	Options   SubnetCreate
}

type PortBulkItem struct {
	ProjectID string
	NetworkID string
	Request   PortCreate
}

func (s *Service) CreateNetworks(items []NetworkBulkItem) ([]domain.Network, error) {
	return createAllOrNone(s, items, func(item NetworkBulkItem) (domain.Network, error) {
		return s.createNetworkLocked(item.ProjectID, item.Request)
	})
}

func (s *Service) CreateSubnets(items []SubnetBulkItem) ([]domain.Subnet, error) {
	return createAllOrNone(s, items, func(item SubnetBulkItem) (domain.Subnet, error) {
		return s.createSubnetLocked(item.ProjectID, item.NetworkID, item.Options)
	})
}

func (s *Service) CreatePorts(items []PortBulkItem) ([]domain.Port, error) {
	return createAllOrNone(s, items, func(item PortBulkItem) (domain.Port, error) {
		return s.createPortLocked(item.ProjectID, item.NetworkID, item.Request)
	})
}

// FitsQuota reports whether a project can hold that many more resources.
func (s *Service) FitsQuota(resource, projectID string, requested int) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	quota := s.quotaLocked(projectID)
	var limit, used int
	switch resource {
	case "network":
		limit, used = quota.Network, s.networkUsageLocked(projectID)
	case "subnet":
		limit, used = quota.Subnet, s.subnetUsageLocked(projectID)
	case "port":
		limit, used = quota.Port, s.portUsageLocked(projectID)
	}
	return limit == unlimitedQuota || used+requested <= limit
}

func createAllOrNone[T, R any](s *Service, items []T, create func(T) (R, error)) ([]R, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	networks, subnets, ports := maps.Clone(s.networks), maps.Clone(s.subnets), maps.Clone(s.ports)
	groups, ruleGroups := maps.Clone(s.securityGroups), maps.Clone(s.securityGroupRuleGroups)
	defaultGroups, policies := maps.Clone(s.defaultSecurityGroups), maps.Clone(s.rbacPolicies)
	attributeIDs := s.standardAttrIDs

	created := make([]R, len(items))
	for i, item := range items {
		result, err := create(item)
		if err != nil {
			s.networks, s.subnets, s.ports = networks, subnets, ports
			s.securityGroups, s.securityGroupRuleGroups = groups, ruleGroups
			s.defaultSecurityGroups, s.rbacPolicies = defaultGroups, policies
			s.standardAttrIDs = attributeIDs
			return nil, &BulkItemError{Index: i, Err: err}
		}
		created[i] = result
	}
	return created, nil
}
