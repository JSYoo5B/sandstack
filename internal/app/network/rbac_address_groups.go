package network

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func (s *Service) visibleAddressGroup(group domain.AddressGroup, projectID string) bool {
	return group.ProjectID == projectID || s.addressGroupSharedWith(group.ID, projectID)
}

func (s *Service) addressGroupSharedWith(groupID, projectID string) bool {
	for _, policy := range s.rbacPolicies {
		if policy.ObjectType == domain.RBACObjectAddressGroup && policy.ObjectID == groupID &&
			policy.SharesWith(projectID) {
			return true
		}
	}
	return false
}

// ensureAddressGroupTargetReleasable keeps every project whose rules name the
// group able to see it, including the owner when a wildcard share is removed.
func (s *Service) ensureAddressGroupTargetReleasable(policy domain.RBACPolicy) error {
	target := policy.TargetProject
	if target == s.addressGroups[policy.ObjectID].ProjectID {
		return nil
	}
	wildcard := target == domain.RBACTargetAllProjects
	var shared []string
	for _, other := range s.rbacPolicies {
		if other.ObjectType != domain.RBACObjectAddressGroup || other.ObjectID != policy.ObjectID {
			continue
		}
		if !wildcard && other.TargetProject == domain.RBACTargetAllProjects {
			return nil
		}
		if other.TargetProject != domain.RBACTargetAllProjects {
			shared = append(shared, other.TargetProject)
		}
	}
	for _, group := range s.securityGroups {
		bound := slices.ContainsFunc(group.Rules, func(rule domain.SecurityGroupRule) bool {
			return rule.RemoteAddressGroupID == policy.ObjectID
		})
		if bound && (wildcard && !slices.Contains(shared, group.ProjectID) || !wildcard && group.ProjectID == target) {
			return &RBACPolicyInUseError{TargetProject: target}
		}
	}
	return nil
}
