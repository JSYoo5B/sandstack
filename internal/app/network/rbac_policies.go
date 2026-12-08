package network

import (
	"errors"
	"slices"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

var (
	ErrRBACPolicyNotFound       = errors.New("RBAC policy not found")
	ErrRBACPolicyDuplicate      = errors.New("an RBAC policy already exists with those values")
	ErrRBACPolicyInUse          = errors.New("RBAC policy is required by ports of the target project")
	ErrRBACObjectTypeUnknown    = errors.New("RBAC object type is not supported")
	ErrRBACInvalidAction        = errors.New("RBAC action is not valid for the object type")
	ErrRBACNetworkNotOwned      = errors.New("only the network owner can manage its RBAC policies")
	ErrRBACPolicyTargetRequired = errors.New("RBAC policy target project is required")
)

var networkRBACActions = []string{domain.RBACActionAccessShared, domain.RBACActionAccessExternal}

func NetworkRBACActions() []string {
	return slices.Clone(networkRBACActions)
}

type RBACPolicyCreate struct {
	ObjectType    string
	ObjectID      string
	TargetProject string
	Action        string
}

type RBACPolicyFilter struct {
	IDs            []string
	ObjectTypes    []string
	ObjectIDs      []string
	TargetProjects []string
	Actions        []string
	ProjectIDs     []string
	TenantIDs      []string
}

func (f RBACPolicyFilter) matches(policy domain.RBACPolicy) bool {
	return matchesAny(f.IDs, policy.ID) &&
		matchesAny(f.ObjectTypes, policy.ObjectType) &&
		matchesAny(f.ObjectIDs, policy.ObjectID) &&
		matchesAny(f.TargetProjects, policy.TargetProject) &&
		matchesAny(f.Actions, policy.Action) &&
		matchesAny(f.ProjectIDs, policy.ProjectID) &&
		matchesAny(f.TenantIDs, policy.ProjectID)
}

func matchesAny(values []string, value string) bool {
	return len(values) == 0 || slices.Contains(values, value)
}

func (s *Service) CreateRBACPolicy(projectID string, request RBACPolicyCreate) (domain.RBACPolicy, error) {
	if request.ObjectType != domain.RBACObjectNetwork {
		return domain.RBACPolicy{}, ErrRBACObjectTypeUnknown
	}
	if request.TargetProject == "" {
		return domain.RBACPolicy{}, ErrRBACPolicyTargetRequired
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.checkRBACPolicyQuotaLocked(projectID); err != nil {
		return domain.RBACPolicy{}, err
	}

	network, ok := s.networks[request.ObjectID]
	if !ok || !s.visibleNetwork(network, projectID) {
		return domain.RBACPolicy{}, &NetworkNotFoundError{ID: request.ObjectID}
	}
	if network.ProjectID != projectID {
		return domain.RBACPolicy{}, ErrRBACNetworkNotOwned
	}
	if !slices.Contains(networkRBACActions, request.Action) {
		return domain.RBACPolicy{}, ErrRBACInvalidAction
	}
	if s.rbacPolicyExists("", request.ObjectID, request.Action, request.TargetProject) {
		return domain.RBACPolicy{}, ErrRBACPolicyDuplicate
	}
	id, err := s.allocateID(nil)
	if err != nil {
		return domain.RBACPolicy{}, err
	}
	policy := domain.RBACPolicy{
		ID:            id,
		ProjectID:     projectID,
		ObjectType:    request.ObjectType,
		ObjectID:      request.ObjectID,
		TargetProject: request.TargetProject,
		Action:        request.Action,
	}
	s.rbacPolicies[id] = policy
	s.reviseNetwork(network.ID)
	return policy, nil
}

func (s *Service) GetRBACPolicy(projectID, policyID string) (domain.RBACPolicy, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.ownedRBACPolicy(projectID, policyID)
}

func (s *Service) ListRBACPolicies(projectID string, filter RBACPolicyFilter) []domain.RBACPolicy {
	s.mu.RLock()
	defer s.mu.RUnlock()

	policies := []domain.RBACPolicy{}
	for _, policy := range s.rbacPolicies {
		if policy.ProjectID == projectID && filter.matches(policy) {
			policies = append(policies, policy)
		}
	}
	slices.SortFunc(policies, func(a, b domain.RBACPolicy) int { return strings.Compare(a.ID, b.ID) })
	return policies
}

func (s *Service) UpdateRBACPolicyTarget(projectID, policyID, targetProject string) (domain.RBACPolicy, error) {
	if targetProject == "" {
		return domain.RBACPolicy{}, ErrRBACPolicyTargetRequired
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	policy, err := s.ownedRBACPolicy(projectID, policyID)
	if err != nil {
		return domain.RBACPolicy{}, err
	}
	network := s.networks[policy.ObjectID]
	if network.ProjectID != projectID {
		return domain.RBACPolicy{}, ErrRBACNetworkNotOwned
	}
	if policy.TargetProject == targetProject {
		return policy, nil
	}
	if err := s.ensureTargetReleasable(policy, network); err != nil {
		return domain.RBACPolicy{}, err
	}
	if s.rbacPolicyExists(policy.ID, policy.ObjectID, policy.Action, targetProject) {
		return domain.RBACPolicy{}, ErrRBACPolicyDuplicate
	}
	policy.TargetProject = targetProject
	s.rbacPolicies[policyID] = policy
	s.reviseNetwork(network.ID)
	return policy, nil
}

func (s *Service) DeleteRBACPolicy(projectID, policyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	policy, err := s.ownedRBACPolicy(projectID, policyID)
	if err != nil {
		return err
	}
	if err := s.ensureTargetReleasable(policy, s.networks[policy.ObjectID]); err != nil {
		return err
	}
	delete(s.rbacPolicies, policyID)
	s.reviseNetwork(policy.ObjectID)
	return nil
}

func (s *Service) NetworkShared(projectID, networkID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.networkSharedWith(networkID, projectID)
}

func (s *Service) ownedRBACPolicy(projectID, policyID string) (domain.RBACPolicy, error) {
	policy, ok := s.rbacPolicies[policyID]
	if !ok || policy.ProjectID != projectID {
		return domain.RBACPolicy{}, ErrRBACPolicyNotFound
	}
	return policy, nil
}

func (s *Service) rbacPolicyExists(exceptID, objectID, action, targetProject string) bool {
	for _, policy := range s.rbacPolicies {
		if policy.ID != exceptID && policy.ObjectID == objectID &&
			policy.Action == action && policy.TargetProject == targetProject {
			return true
		}
	}
	return false
}

func (s *Service) networkSharedWith(networkID, projectID string) bool {
	for _, policy := range s.rbacPolicies {
		if policy.ObjectID == networkID && policy.SharesWith(projectID) {
			return true
		}
	}
	return false
}

func (s *Service) visibleNetwork(network domain.Network, projectID string) bool {
	return network.ProjectID == projectID || network.External || s.networkSharedWith(network.ID, projectID)
}

func (s *Service) ensureTargetReleasable(policy domain.RBACPolicy, network domain.Network) error {
	target := policy.TargetProject
	if policy.Action != domain.RBACActionAccessShared || target == network.ProjectID {
		return nil
	}
	if target == domain.RBACTargetAllProjects {
		allowed := []string{network.ProjectID}
		for _, other := range s.rbacPolicies {
			if other.ObjectID == network.ID && other.Action == domain.RBACActionAccessShared &&
				other.TargetProject != domain.RBACTargetAllProjects {
				allowed = append(allowed, other.TargetProject)
			}
		}
		for _, port := range s.ports {
			if port.NetworkID == network.ID && port.ProjectID != "" && !slices.Contains(allowed, port.ProjectID) {
				return ErrRBACPolicyInUse
			}
		}
		return nil
	}
	if s.rbacPolicyExists("", network.ID, domain.RBACActionAccessShared, domain.RBACTargetAllProjects) {
		return nil
	}
	for _, port := range s.ports {
		if port.NetworkID == network.ID && port.ProjectID == target {
			return ErrRBACPolicyInUse
		}
	}
	return nil
}

func (s *Service) deleteNetworkRBACPolicies(networkID string) {
	for id, policy := range s.rbacPolicies {
		if policy.ObjectID == networkID {
			delete(s.rbacPolicies, id)
		}
	}
}

func (s *Service) reviseNetwork(networkID string) {
	if network, ok := s.networks[networkID]; ok {
		s.revise(&network.StandardAttributes)
		s.networks[networkID] = network
	}
}
