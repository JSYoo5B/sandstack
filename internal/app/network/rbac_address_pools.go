package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrRBACScopeUnavailable = errors.New("target project doesn't have access to the associated address scope")

type RBACScopeUnavailableError struct{ SubnetPoolID string }

func (e *RBACScopeUnavailableError) Error() string { return ErrRBACScopeUnavailable.Error() }
func (e *RBACScopeUnavailableError) Unwrap() error { return ErrRBACScopeUnavailable }

func (s *Service) objectSharedWith(objectType, objectID, projectID string) bool {
	for _, policy := range s.rbacPolicies {
		if policy.ObjectType == objectType && policy.ObjectID == objectID && policy.SharesWith(projectID) {
			return true
		}
	}
	return false
}

func (s *Service) objectSharedWithAny(objectType, objectID string) bool {
	for _, policy := range s.rbacPolicies {
		if policy.ObjectType == objectType && policy.ObjectID == objectID &&
			policy.Action == domain.RBACActionAccessShared {
			return true
		}
	}
	return false
}

func (s *Service) AddressScopeShared(projectID, scopeID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.objectSharedWith(domain.RBACObjectAddressScope, scopeID, projectID)
}

func (s *Service) SubnetPoolShared(projectID, poolID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.objectSharedWith(domain.RBACObjectSubnetPool, poolID, projectID)
}

func (s *Service) addressScopeView(scope domain.AddressScope, projectID string) domain.AddressScope {
	scope.Shared = s.objectSharedWith(domain.RBACObjectAddressScope, scope.ID, projectID)
	return scope
}

func (s *Service) subnetPoolView(pool domain.SubnetPool, projectID string) domain.SubnetPool {
	pool = copySubnetPool(pool)
	pool.Shared = s.objectSharedWith(domain.RBACObjectSubnetPool, pool.ID, projectID)
	return pool
}

func (s *Service) visibleAddressScope(scope domain.AddressScope, projectID string) bool {
	return scope.ProjectID == projectID ||
		s.objectSharedWith(domain.RBACObjectAddressScope, scope.ID, projectID)
}

func (s *Service) visibleSubnetPool(pool domain.SubnetPool, projectID string) bool {
	return pool.ProjectID == projectID || s.objectSharedWith(domain.RBACObjectSubnetPool, pool.ID, projectID)
}

func (s *Service) shareWithAllLocked(projectID, objectType, objectID string) error {
	id, err := s.allocateID(nil)
	if err != nil {
		return err
	}
	s.rbacPolicies[id] = domain.RBACPolicy{
		ID: id, ProjectID: projectID, ObjectType: objectType, ObjectID: objectID,
		TargetProject: domain.RBACTargetAllProjects, Action: domain.RBACActionAccessShared,
	}
	return nil
}

func (s *Service) checkPoolScopeAccessLocked(poolID, scopeID, targetProject string) error {
	if scopeID == "" || s.objectSharedWith(domain.RBACObjectAddressScope, scopeID, targetProject) {
		return nil
	}
	return &RBACScopeUnavailableError{SubnetPoolID: poolID}
}

func (s *Service) ensureIPAMTargetReleasable(policy domain.RBACPolicy) error {
	var owner string
	var bound []string
	if policy.ObjectType == domain.RBACObjectAddressScope {
		owner = s.addressScopes[policy.ObjectID].ProjectID
		for _, pool := range s.subnetPools {
			if pool.AddressScopeID == policy.ObjectID {
				bound = append(bound, pool.ProjectID)
			}
		}
	} else {
		owner = s.subnetPools[policy.ObjectID].ProjectID
		for _, subnet := range s.subnets {
			if subnet.SubnetPoolID == policy.ObjectID {
				bound = append(bound, subnet.ProjectID)
			}
		}
	}

	target := policy.TargetProject
	if target == owner {
		return nil
	}
	wildcard := target == domain.RBACTargetAllProjects
	var shared []string
	for _, other := range s.rbacPolicies {
		if other.ObjectType != policy.ObjectType || other.ObjectID != policy.ObjectID {
			continue
		}
		if !wildcard && other.TargetProject == domain.RBACTargetAllProjects {
			return nil
		}
		if other.TargetProject != domain.RBACTargetAllProjects {
			shared = append(shared, other.TargetProject)
		}
	}
	inUse := slices.ContainsFunc(bound, func(project string) bool {
		if wildcard {
			return !slices.Contains(shared, project)
		}
		return project == target
	})
	if inUse {
		return &RBACPolicyInUseError{TargetProject: target}
	}
	return nil
}
