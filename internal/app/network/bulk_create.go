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

type SecurityGroupBulkItem struct {
	ProjectID   string
	Name        string
	Description string
	Stateful    bool
}

func (s *Service) CreateSecurityGroups(items []SecurityGroupBulkItem) ([]domain.SecurityGroup, error) {
	return createAllOrNone(s, items, func(item SecurityGroupBulkItem) (domain.SecurityGroup, error) {
		return s.createSecurityGroupLocked(item.ProjectID, item.Name, item.Description, item.Stateful)
	})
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
	case "security_group":
		limit, used = quota.SecurityGroup, s.securityGroupUsageLocked(projectID)
	}
	return limit == unlimitedQuota || used+requested <= limit
}

// createEach creates the items one after another and deletes them again when one
// fails, as the emulated bulk creation of Neutron's extension controller does.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L402-L436
func createEach[T, R any](items []T, create func(T) (R, error), undo func(R)) ([]R, error) {
	created := make([]R, 0, len(items))
	for i, item := range items {
		result, err := create(item)
		if err != nil {
			for _, done := range created {
				undo(done)
			}
			return nil, &BulkItemError{Index: i, Err: err}
		}
		created = append(created, result)
	}
	return created, nil
}

func (s *Service) CreatePortForwardings(
	scope PortForwardingScope, floatingIPID string, requests []PortForwardingCreate,
) ([]domain.PortForwarding, error) {
	return createEach(requests, func(request PortForwardingCreate) (domain.PortForwarding, error) {
		return s.CreatePortForwarding(scope, floatingIPID, request)
	}, func(forwarding domain.PortForwarding) {
		_ = s.DeletePortForwarding(scope, floatingIPID, forwarding.ID)
	})
}

func (s *Service) CreateQoSRules(
	projectID, policyID, ruleType string, requests []QoSRuleUpdate,
) ([]domain.QoSRule, error) {
	return createEach(requests, func(request QoSRuleUpdate) (domain.QoSRule, error) {
		return s.CreateQoSRule(projectID, policyID, ruleType, request)
	}, func(rule domain.QoSRule) {
		_ = s.DeleteQoSRule(projectID, policyID, ruleType, rule.ID)
	})
}

func createAllOrNone[T, R any](s *Service, items []T, create func(T) (R, error)) ([]R, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	networks, subnets, ports := maps.Clone(s.networks), maps.Clone(s.subnets), maps.Clone(s.ports)
	groups, ruleGroups := maps.Clone(s.securityGroups), maps.Clone(s.securityGroupRuleGroups)
	defaultGroups, policies := maps.Clone(s.defaultSecurityGroups), maps.Clone(s.rbacPolicies)
	routers, floatingIPs := maps.Clone(s.routers), maps.Clone(s.floatingIPs)
	addressScopes, addressGroups := maps.Clone(s.addressScopes), maps.Clone(s.addressGroups)
	subnetPools, trunks := maps.Clone(s.subnetPools), maps.Clone(s.trunks)
	bindings, routerBindings := maps.Clone(s.dhcpBindings), maps.Clone(s.l3Bindings)
	attributeIDs := s.standardAttrIDs

	created := make([]R, len(items))
	for i, item := range items {
		result, err := create(item)
		if err != nil {
			s.networks, s.subnets, s.ports = networks, subnets, ports
			s.securityGroups, s.securityGroupRuleGroups = groups, ruleGroups
			s.defaultSecurityGroups, s.rbacPolicies = defaultGroups, policies
			s.routers, s.floatingIPs = routers, floatingIPs
			s.addressScopes, s.addressGroups = addressScopes, addressGroups
			s.subnetPools, s.trunks = subnetPools, trunks
			s.dhcpBindings, s.l3Bindings = bindings, routerBindings
			s.standardAttrIDs = attributeIDs
			return nil, &BulkItemError{Index: i, Err: err}
		}
		created[i] = result
	}
	return created, nil
}
