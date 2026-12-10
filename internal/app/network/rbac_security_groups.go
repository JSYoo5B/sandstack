package network

import (
	"errors"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var ErrSecurityGroupForbidden = errors.New("security group is owned by another project")
var ErrRBACSecurityGroupInvalid = errors.New("security group RBAC ownership check failed")

type RBACSecurityGroupInvalidError struct {
	ID        string
	ProjectID string
	Missing   bool
}

func (e *RBACSecurityGroupInvalidError) Error() string { return ErrRBACSecurityGroupInvalid.Error() }
func (e *RBACSecurityGroupInvalidError) Unwrap() error { return ErrRBACSecurityGroupInvalid }

type RBACPolicyInUseError struct{ TargetProject string }

func (e *RBACPolicyInUseError) Error() string { return ErrRBACPolicyInUse.Error() }
func (e *RBACPolicyInUseError) Unwrap() error { return ErrRBACPolicyInUse }

// SecurityGroupShared reports sharing granted to this caller, independently of
// ownership. An owner's view is true only when a policy also grants it access.
func (s *Service) SecurityGroupShared(projectID, groupID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.securityGroupSharedWith(groupID, projectID)
}

func (s *Service) securityGroupSharedWith(groupID, projectID string) bool {
	for _, policy := range s.rbacPolicies {
		if policy.ObjectType == domain.RBACObjectSecurityGroup && policy.ObjectID == groupID && policy.SharesWith(projectID) {
			return true
		}
	}
	return false
}

func (s *Service) visibleSecurityGroup(group domain.SecurityGroup, projectID string) bool {
	return group.ProjectID == projectID || s.securityGroupSharedWith(group.ID, projectID)
}

func (s *Service) ensureSecurityGroupTargetReleasable(policy domain.RBACPolicy) error {
	owner := s.securityGroups[policy.ObjectID].ProjectID
	if policy.Action != domain.RBACActionAccessShared || policy.TargetProject == owner {
		return nil
	}
	if policy.TargetProject != domain.RBACTargetAllProjects &&
		s.rbacPolicyExists(
			"", domain.RBACObjectSecurityGroup, policy.ObjectID,
			domain.RBACActionAccessShared, domain.RBACTargetAllProjects,
		) {
		return nil
	}
	allowed := []string{}
	if policy.TargetProject == domain.RBACTargetAllProjects {
		for _, other := range s.rbacPolicies {
			if other.ObjectType == domain.RBACObjectSecurityGroup && other.ObjectID == policy.ObjectID &&
				other.Action == domain.RBACActionAccessShared && other.TargetProject != domain.RBACTargetAllProjects {
				allowed = append(allowed, other.TargetProject)
			}
		}
	}
	for _, port := range s.ports {
		if !slices.Contains(port.SecurityGroups, policy.ObjectID) {
			continue
		}
		if policy.TargetProject == domain.RBACTargetAllProjects {
			if !slices.Contains(allowed, port.ProjectID) {
				return &RBACPolicyInUseError{TargetProject: policy.TargetProject}
			}
		} else if port.ProjectID == policy.TargetProject {
			return &RBACPolicyInUseError{TargetProject: policy.TargetProject}
		}
	}
	return nil
}
