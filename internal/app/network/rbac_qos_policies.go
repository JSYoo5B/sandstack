package network

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// QoSPolicyShared reports whether an RBAC policy grants the policy to the
// project.
func (s *Service) QoSPolicyShared(projectID, policyID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.qosPolicySharedWith(policyID, projectID)
}

func (s *Service) qosPolicySharedWith(policyID, projectID string) bool {
	for _, policy := range s.rbacPolicies {
		if policy.ObjectType == domain.RBACObjectQoSPolicy && policy.ObjectID == policyID &&
			policy.SharesWith(projectID) {
			return true
		}
	}
	return false
}

func (s *Service) qosWildcardPolicy(policyID string) (domain.RBACPolicy, bool) {
	for _, policy := range s.rbacPolicies {
		if policy.ObjectType == domain.RBACObjectQoSPolicy && policy.ObjectID == policyID &&
			policy.TargetProject == domain.RBACTargetAllProjects {
			return policy, true
		}
	}
	return domain.RBACPolicy{}, false
}

// setQoSPolicyShared adds or removes the wildcard RBAC policy behind the shared
// attribute.
func (s *Service) setQoSPolicyShared(projectID, policyID string, shared bool) error {
	policy, found := s.qosWildcardPolicy(policyID)
	switch {
	case found == shared:
		return nil
	case found:
		if err := s.ensureQoSPolicyTargetReleasable(policy); err != nil {
			return err
		}
		delete(s.rbacPolicies, policy.ID)
		return nil
	}
	id, err := s.allocateID(nil)
	if err != nil {
		return err
	}
	s.rbacPolicies[id] = domain.RBACPolicy{
		ID: id, ProjectID: projectID, ObjectType: domain.RBACObjectQoSPolicy, ObjectID: policyID,
		TargetProject: domain.RBACTargetAllProjects, Action: domain.RBACActionAccessShared,
	}
	return nil
}

// ensureQoSPolicyTargetReleasable keeps a grant while a bound network or port
// depends on it. Removing the wildcard grant counts the owner's bindings too.
func (s *Service) ensureQoSPolicyTargetReleasable(policy domain.RBACPolicy) error {
	target := policy.TargetProject
	if target == s.qosPolicies[policy.ObjectID].ProjectID {
		return nil
	}
	if target != domain.RBACTargetAllProjects {
		if _, found := s.qosWildcardPolicy(policy.ObjectID); found {
			return nil
		}
		if slices.Contains(s.qosBoundProjects(policy.ObjectID), target) {
			return &RBACPolicyInUseError{TargetProject: target}
		}
		return nil
	}
	var granted []string
	for _, other := range s.rbacPolicies {
		if other.ObjectType == domain.RBACObjectQoSPolicy && other.ObjectID == policy.ObjectID &&
			other.TargetProject != domain.RBACTargetAllProjects {
			granted = append(granted, other.TargetProject)
		}
	}
	for _, projectID := range s.qosBoundProjects(policy.ObjectID) {
		if !slices.Contains(granted, projectID) {
			return &RBACPolicyInUseError{TargetProject: target}
		}
	}
	return nil
}

func (s *Service) qosBoundProjects(policyID string) []string {
	var projects []string
	for _, network := range s.networks {
		if network.QoSPolicyID == policyID {
			projects = append(projects, network.ProjectID)
		}
	}
	for _, port := range s.ports {
		if port.QoSPolicyID == policyID {
			projects = append(projects, port.ProjectID)
		}
	}
	for _, floatingIP := range s.floatingIPs {
		if floatingIP.QoSPolicyID == policyID {
			projects = append(projects, floatingIP.ProjectID)
		}
	}
	for _, router := range s.routers {
		if router.GatewayQoSPolicyID == policyID {
			projects = append(projects, router.ProjectID)
		}
	}
	return projects
}
