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

type RouterBulkItem struct {
	ProjectID             string
	Name                  string
	Description           string
	AdminStateUp          bool
	Gateway               RouterGatewayUpdate
	AvailabilityZoneHints []string
	Options               RouterOptions
}

type FloatingIPBulkItem struct {
	ProjectID string
	Request   FloatingIPCreate
}

type SecurityGroupBulkItem struct {
	ProjectID   string
	Name        string
	Description string
	Stateful    bool
}

type AddressGroupBulkItem struct {
	ProjectID string
	Request   AddressGroupCreate
}

type AddressScopeBulkItem struct {
	ProjectID string
	Request   AddressScopeCreate
}

type SubnetPoolBulkItem struct {
	ProjectID string
	Caller    Caller
	Request   SubnetPoolCreate
}

type TrunkBulkItem struct {
	ProjectID string
	Caller    TrunkCaller
	Request   TrunkCreate
}

func (s *Service) CreateRouters(items []RouterBulkItem) ([]domain.Router, error) {
	return createAllOrNone(s, items, func(item RouterBulkItem) (domain.Router, error) {
		return s.createRouterLocked(
			item.ProjectID, item.Name, item.Description, item.AdminStateUp, item.Gateway, item.AvailabilityZoneHints,
			item.Options,
		)
	})
}

func (s *Service) CreateFloatingIPs(items []FloatingIPBulkItem) ([]domain.FloatingIP, error) {
	return createAllOrNone(s, items, func(item FloatingIPBulkItem) (domain.FloatingIP, error) {
		return s.createFloatingIPLocked(item.ProjectID, item.Request)
	})
}

func (s *Service) CreateSecurityGroups(items []SecurityGroupBulkItem) ([]domain.SecurityGroup, error) {
	return createAllOrNone(s, items, func(item SecurityGroupBulkItem) (domain.SecurityGroup, error) {
		return s.createSecurityGroupLocked(item.ProjectID, item.Name, item.Description, item.Stateful)
	})
}

func (s *Service) CreateAddressGroups(items []AddressGroupBulkItem) ([]domain.AddressGroup, error) {
	return createAllOrNone(s, items, func(item AddressGroupBulkItem) (domain.AddressGroup, error) {
		return s.createAddressGroupLocked(item.ProjectID, item.Request)
	})
}

func (s *Service) CreateAddressScopes(items []AddressScopeBulkItem) ([]domain.AddressScope, error) {
	return createAllOrNone(s, items, func(item AddressScopeBulkItem) (domain.AddressScope, error) {
		return s.createAddressScopeLocked(item.ProjectID, item.Request)
	})
}

func (s *Service) CreateSubnetPools(items []SubnetPoolBulkItem) ([]domain.SubnetPool, error) {
	return createAllOrNone(s, items, func(item SubnetPoolBulkItem) (domain.SubnetPool, error) {
		return s.createSubnetPoolLocked(item.ProjectID, item.Caller, item.Request)
	})
}

func (s *Service) CreateTrunks(items []TrunkBulkItem) ([]domain.Trunk, error) {
	return createAllOrNone(s, items, func(item TrunkBulkItem) (domain.Trunk, error) {
		return s.createTrunkLocked(item.ProjectID, item.Caller, item.Request)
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
	case "router":
		limit, used = quota.Router, s.routerUsageLocked(projectID)
	case "floatingip":
		limit, used = quota.FloatingIP, s.floatingIPUsageLocked(projectID)
	case "security_group":
		limit, used = quota.SecurityGroup, s.securityGroupUsageLocked(projectID)
	case "subnetpool":
		limit, used = quota.SubnetPool, s.subnetPoolUsageLocked(projectID)
	}
	return limit == unlimitedQuota || used+requested <= limit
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
