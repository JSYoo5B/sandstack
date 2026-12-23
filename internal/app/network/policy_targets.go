package network

import (
	"github.com/JSYoo5B/sandstack/internal/app/policy"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func ownerTarget(id, projectID string) policy.Target {
	return policy.Target{"id": id, "project_id": projectID, "tenant_id": projectID}
}

func TargetOwner(target policy.Target) string {
	owner, _ := target["project_id"].(string)
	return owner
}

func (s *Service) NetworkTarget(viewerProjectID, networkID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	network, found := s.networks[networkID]
	if !found {
		return nil, false
	}
	target := ownerTarget(network.ID, network.ProjectID)
	target["shared"] = s.networkSharedWith(network.ID, viewerProjectID)
	target["router:external"] = network.External
	return target, true
}

func (s *Service) ForeignUnsharedNetwork(projectID, networkID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	network, found := s.networks[networkID]
	return found && network.ProjectID != projectID && s.visibleNetwork(network, projectID) &&
		!s.networkSharedWith(networkID, projectID)
}

func (s *Service) NetworkParentTarget(projectID, networkID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	network, found := s.networks[networkID]
	if !found {
		return nil, false
	}
	return s.networkParentTargetLocked(projectID, network), true
}

func (s *Service) networkParentTargetLocked(projectID string, network domain.Network) policy.Target {
	return policy.Target{
		"project_id":         projectID,
		"tenant_id":          projectID,
		"network_id":         network.ID,
		"network:project_id": network.ProjectID,
		NetworkSharedField:   s.networkSharedWith(network.ID, projectID),
	}
}

func (s *Service) SubnetTarget(viewerProjectID, subnetID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	subnet, found := s.subnets[subnetID]
	if !found {
		return nil, false
	}
	target := ownerTarget(subnet.ID, subnet.ProjectID)
	target["network_id"] = subnet.NetworkID
	target["network:project_id"] = s.networks[subnet.NetworkID].ProjectID
	target["shared"] = s.networkSharedWith(subnet.NetworkID, viewerProjectID)
	target["router:external"] = s.networks[subnet.NetworkID].External
	return target, true
}

func (s *Service) PortTarget(portID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	port, found := s.ports[portID]
	if !found {
		return nil, false
	}
	target := s.networkParentTargetLocked(port.ProjectID, s.networks[port.NetworkID])
	target["id"] = port.ID
	target["network_id"] = port.NetworkID
	target["device_owner"] = port.DeviceOwner
	target["device_id"] = port.DeviceID
	return target, true
}

func (s *Service) RouterTarget(routerID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	router, found := s.routers[routerID]
	if !found {
		return nil, false
	}
	return ownerTarget(router.ID, router.ProjectID), true
}

func (s *Service) FloatingIPTarget(floatingIPID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	floatingIP, found := s.floatingIPs[floatingIPID]
	if !found {
		return nil, false
	}
	return ownerTarget(floatingIP.ID, floatingIP.ProjectID), true
}

func (s *Service) SecurityGroupTarget(viewerProjectID, groupID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	group, found := s.securityGroups[groupID]
	if !found {
		return nil, false
	}
	target := ownerTarget(group.ID, group.ProjectID)
	target["shared"] = s.securityGroupSharedWith(group.ID, viewerProjectID)
	return target, true
}

func (s *Service) SecurityGroupParentTarget(projectID, groupID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	group, found := s.securityGroups[groupID]
	if !found {
		return nil, false
	}
	return policy.Target{
		"project_id":                projectID,
		"tenant_id":                 projectID,
		"security_group_id":         group.ID,
		"security_group:project_id": group.ProjectID,
	}, true
}

func (s *Service) SecurityGroupRuleTarget(ruleID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	groupID, found := s.securityGroupRuleGroups[ruleID]
	if !found {
		return nil, false
	}
	group, found := s.securityGroups[groupID]
	if !found {
		return nil, false
	}
	target := ownerTarget(ruleID, group.ProjectID)
	target["security_group_id"] = group.ID
	target["security_group:project_id"] = group.ProjectID
	return target, true
}

func (s *Service) RBACPolicyTarget(policyID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rbacPolicy, found := s.rbacPolicies[policyID]
	if !found {
		return nil, false
	}
	target := ownerTarget(rbacPolicy.ID, rbacPolicy.ProjectID)
	target["object_type"] = rbacPolicy.ObjectType
	target["object_id"] = rbacPolicy.ObjectID
	target["action"] = rbacPolicy.Action
	target["target_tenant"] = rbacPolicy.TargetProject
	target["target_project"] = rbacPolicy.TargetProject
	return target, true
}

func (s *Service) SubnetPoolTarget(poolID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	pool, found := s.subnetPools[poolID]
	if !found {
		return nil, false
	}
	target := ownerTarget(pool.ID, pool.ProjectID)
	target["shared"] = s.objectSharedWithAny(domain.RBACObjectSubnetPool, pool.ID)
	target["is_default"] = pool.IsDefault
	return target, true
}

func (s *Service) AddressScopeTarget(scopeID string) (policy.Target, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	scope, found := s.addressScopes[scopeID]
	if !found {
		return nil, false
	}
	target := ownerTarget(scope.ID, scope.ProjectID)
	target["shared"] = s.objectSharedWithAny(domain.RBACObjectAddressScope, scope.ID)
	return target, true
}
