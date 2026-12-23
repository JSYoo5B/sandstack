package network

import (
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// NetworkSharingInUseError refuses to unshare a network that other projects use.
type NetworkSharingInUseError struct{ Name string }

func (e *NetworkSharingInUseError) Error() string {
	return "Unable to reconfigure sharing settings for network " + e.Name + ". Multiple projects are using it."
}

func (s *Service) wildcardSharingPolicy(networkID string) string {
	for id, policy := range s.rbacPolicies {
		if policy.ObjectType == domain.RBACObjectNetwork && policy.ObjectID == networkID &&
			policy.Action == domain.RBACActionAccessShared && policy.TargetProject == domain.RBACTargetAllProjects {
			return id
		}
	}
	return ""
}

func (s *Service) checkUnshareNetworkLocked(network domain.Network) error {
	if s.wildcardSharingPolicy(network.ID) == "" {
		return nil
	}
	allowed := []string{network.ProjectID}
	for _, policy := range s.rbacPolicies {
		if policy.ObjectType == domain.RBACObjectNetwork && policy.ObjectID == network.ID &&
			policy.Action == domain.RBACActionAccessShared && policy.TargetProject != domain.RBACTargetAllProjects {
			allowed = append(allowed, policy.TargetProject)
		}
	}
	users := []string{}
	for _, port := range s.ports {
		if port.NetworkID == network.ID && !strings.HasPrefix(port.DeviceOwner, "network:") {
			users = append(users, port.ProjectID)
		}
	}
	for _, subnetID := range network.SubnetIDs {
		users = append(users, s.subnets[subnetID].ProjectID)
	}
	if slices.ContainsFunc(users, func(project string) bool { return !slices.Contains(allowed, project) }) {
		return &NetworkSharingInUseError{Name: network.Name}
	}
	return nil
}

func (s *Service) setNetworkSharedLocked(network domain.Network, shared *bool) (bool, error) {
	if shared == nil {
		return false, nil
	}
	policyID := s.wildcardSharingPolicy(network.ID)
	if *shared == (policyID != "") {
		return false, nil
	}
	if !*shared {
		delete(s.rbacPolicies, policyID)
		return true, nil
	}
	id, err := s.allocateID(nil)
	if err != nil {
		return false, err
	}
	s.rbacPolicies[id] = domain.RBACPolicy{
		ID: id, ProjectID: network.ProjectID, ObjectType: domain.RBACObjectNetwork, ObjectID: network.ID,
		TargetProject: domain.RBACTargetAllProjects, Action: domain.RBACActionAccessShared,
	}
	return true, nil
}
