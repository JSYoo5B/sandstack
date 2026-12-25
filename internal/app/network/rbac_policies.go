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

var rbacSupportedObjects = []string{
	domain.RBACObjectNetwork, domain.RBACObjectSecurityGroup, domain.RBACObjectAddressGroup,
	domain.RBACObjectAddressScope, domain.RBACObjectSubnetPool,
	domain.RBACObjectQoSPolicy,
}

func SupportsRBACObject(objectType string) bool {
	return slices.Contains(rbacSupportedObjects, objectType)
}

var networkRBACActions = []string{domain.RBACActionAccessShared, domain.RBACActionAccessExternal}

func RBACActions(objectType string) []string {
	return slices.Clone(rbacObjectActions(objectType))
}

func NetworkRBACActions() []string {
	return slices.Clone(networkRBACActions)
}

type RBACPolicyCreate struct {
	ObjectType    string
	ObjectID      string
	TargetProject string
	Action        string
	Admin         bool
}

type RBACPolicyFilter struct {
	IDs            []string
	ObjectTypes    []string
	ObjectIDs      []string
	TargetProjects []string
	Actions        []string
	ProjectIDs     []string
	TenantIDs      []string
	AllProjects    bool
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
	if !slices.Contains(rbacSupportedObjects, request.ObjectType) {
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

	// Neutron's callbacks look up a network only for its two actions, so the
	// model refuses any other action without one.
	if request.ObjectType == domain.RBACObjectNetwork && !slices.Contains(networkRBACActions, request.Action) {
		return domain.RBACPolicy{}, ErrRBACInvalidAction
	}
	if err := s.validateRBACObjectOwner(projectID, request.ObjectType, request.ObjectID, request.Admin); err != nil {
		return domain.RBACPolicy{}, err
	}
	if request.ObjectType == domain.RBACObjectSubnetPool {
		scopeID := s.subnetPools[request.ObjectID].AddressScopeID
		if err := s.checkPoolScopeAccessLocked(request.ObjectID, scopeID, request.TargetProject); err != nil {
			return domain.RBACPolicy{}, err
		}
	}
	if !slices.Contains(rbacObjectActions(request.ObjectType), request.Action) {
		return domain.RBACPolicy{}, ErrRBACInvalidAction
	}
	if s.rbacPolicyExists("", request.ObjectType, request.ObjectID, request.Action, request.TargetProject) {
		return domain.RBACPolicy{}, ErrRBACPolicyDuplicate
	}
	if request.Action == domain.RBACActionAccessExternal {
		network := s.networks[request.ObjectID]
		if err := s.setExternalLocked(&network, true, false); err != nil {
			return domain.RBACPolicy{}, err
		}
		s.networks[network.ID] = network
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
	s.reviseRBACObject(policy)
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
		if (filter.AllProjects || policy.ProjectID == projectID) && filter.matches(policy) {
			policies = append(policies, policy)
		}
	}
	slices.SortFunc(policies, func(a, b domain.RBACPolicy) int { return strings.Compare(a.ID, b.ID) })
	return policies
}

func (s *Service) UpdateRBACPolicyTarget(projectID, policyID, targetProject string) (domain.RBACPolicy, error) {
	return s.UpdateRBACPolicyTargetAs(projectID, policyID, targetProject, false)
}

func (s *Service) UpdateRBACPolicyTargetAs(
	projectID, policyID, targetProject string, admin bool, ifMatch ...*RevisionMatch,
) (domain.RBACPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	policy, err := s.ownedRBACPolicy(projectID, policyID)
	if err != nil {
		return domain.RBACPolicy{}, err
	}
	// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/external_net_db.py#L201-L217
	if policy.Action != domain.RBACActionAccessExternal {
		if err := s.validateRBACObjectOwner(projectID, policy.ObjectType, policy.ObjectID, admin); err != nil {
			return domain.RBACPolicy{}, err
		}
	}
	if targetProject == "" {
		if !s.sharesNetworkWithOwner(policy) {
			return domain.RBACPolicy{}, ErrRBACPolicyTargetRequired
		}
		targetProject = policy.TargetProject
	}
	if policy.TargetProject == targetProject {
		if err := refuseRevision(ifMatch); err != nil {
			return domain.RBACPolicy{}, err
		}
		return policy, nil
	}
	if policy.Action == domain.RBACActionAccessExternal {
		if err := s.ensureExternalTargetReleasable(policy, targetProject); err != nil {
			return domain.RBACPolicy{}, err
		}
	} else if policy.ObjectType == domain.RBACObjectNetwork || targetProject != domain.RBACTargetAllProjects {
		if err := s.ensureRBACPolicyTargetReleasable(policy); err != nil {
			return domain.RBACPolicy{}, err
		}
	}
	if err := refuseRevision(ifMatch); err != nil {
		return domain.RBACPolicy{}, err
	}
	if s.rbacPolicyExists(policy.ID, policy.ObjectType, policy.ObjectID, policy.Action, targetProject) {
		return domain.RBACPolicy{}, ErrRBACPolicyDuplicate
	}
	policy.TargetProject = targetProject
	s.rbacPolicies[policyID] = policy
	s.reviseRBACObject(policy)
	return policy, nil
}

// sharesNetworkWithOwner reports the policies whose update Neutron accepts
// before it reads the new target.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L290-L298
func (s *Service) sharesNetworkWithOwner(policy domain.RBACPolicy) bool {
	return policy.ObjectType == domain.RBACObjectNetwork && policy.Action != domain.RBACActionAccessExternal &&
		policy.TargetProject == s.networks[policy.ObjectID].ProjectID
}

func (s *Service) DeleteRBACPolicy(projectID, policyID string, ifMatch ...*RevisionMatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	policy, err := s.ownedRBACPolicy(projectID, policyID)
	if err != nil {
		return err
	}
	if err := s.ensureRBACPolicyTargetReleasable(policy); err != nil {
		return err
	}
	if err := refuseRevision(ifMatch); err != nil {
		return err
	}
	delete(s.rbacPolicies, policyID)
	s.reviseRBACObject(policy)
	if policy.Action == domain.RBACActionAccessExternal &&
		len(s.externalPolicyTargetsLocked(policy.ObjectID, "")) == 0 {
		network := s.networks[policy.ObjectID]
		if s.setExternalLocked(&network, false, false) == nil {
			s.networks[network.ID] = network
		}
	}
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

func (s *Service) rbacPolicyExists(exceptID, objectType, objectID, action, targetProject string) bool {
	for _, policy := range s.rbacPolicies {
		if policy.ID != exceptID && policy.ObjectType == objectType && policy.ObjectID == objectID &&
			policy.Action == action && policy.TargetProject == targetProject {
			return true
		}
	}
	return false
}

func (s *Service) networkSharedWith(networkID, projectID string) bool {
	for _, policy := range s.rbacPolicies {
		if policy.ObjectType == domain.RBACObjectNetwork && policy.ObjectID == networkID && policy.SharesWith(projectID) {
			return true
		}
	}
	return false
}

func (s *Service) networkTargets(networkID, projectID string) bool {
	for _, policy := range s.rbacPolicies {
		if policy.ObjectType == domain.RBACObjectNetwork && policy.ObjectID == networkID &&
			policy.Action == domain.RBACActionAccessShared && policy.TargetProject == projectID {
			return true
		}
	}
	return false
}

func (s *Service) visibleNetwork(network domain.Network, projectID string) bool {
	return network.ProjectID == projectID || s.networkExternalTo(network, projectID) ||
		s.networkSharedWith(network.ID, projectID)
}

func (s *Service) ensureTargetReleasable(policy domain.RBACPolicy, network domain.Network) error {
	target := policy.TargetProject
	if policy.Action != domain.RBACActionAccessShared || target == network.ProjectID {
		return nil
	}
	if target == domain.RBACTargetAllProjects {
		allowed := []string{network.ProjectID}
		for _, other := range s.rbacPolicies {
			if other.ObjectType == domain.RBACObjectNetwork && other.ObjectID == network.ID && other.Action == domain.RBACActionAccessShared &&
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
	if s.rbacPolicyExists("", domain.RBACObjectNetwork, network.ID, domain.RBACActionAccessShared, domain.RBACTargetAllProjects) {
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
	s.deleteRBACPoliciesForObject(domain.RBACObjectNetwork, networkID)
}

func (s *Service) deleteRBACPoliciesForObject(objectType, objectID string) {
	for id, policy := range s.rbacPolicies {
		if policy.ObjectType == objectType && policy.ObjectID == objectID {
			delete(s.rbacPolicies, id)
		}
	}
}

func rbacObjectActions(objectType string) []string {
	if objectType == domain.RBACObjectNetwork {
		return networkRBACActions
	}
	return []string{domain.RBACActionAccessShared}
}

func (s *Service) validateRBACObjectOwner(projectID, objectType, objectID string, admin bool) error {
	if objectType == domain.RBACObjectSecurityGroup {
		group, exists := s.securityGroups[objectID]
		if !exists || !admin && group.ProjectID != projectID {
			return &RBACSecurityGroupInvalidError{ID: objectID, ProjectID: projectID, Missing: !exists}
		}
		return nil
	}
	if objectType == domain.RBACObjectAddressGroup {
		group, exists := s.addressGroups[objectID]
		if !exists || !admin && group.ProjectID != projectID {
			return &RBACSecurityGroupInvalidError{ID: objectID, ProjectID: projectID, Missing: !exists}
		}
		return nil
	}
	if objectType == domain.RBACObjectQoSPolicy {
		item, exists := s.qosPolicies[objectID]
		if !exists || !admin && item.ProjectID != projectID {
			return &RBACSecurityGroupInvalidError{ID: objectID, ProjectID: projectID, Missing: !exists}
		}
		return nil
	}
	if objectType == domain.RBACObjectAddressScope {
		scope, exists := s.addressScopes[objectID]
		if !exists || !admin && scope.ProjectID != projectID {
			return &RBACSecurityGroupInvalidError{ID: objectID, ProjectID: projectID, Missing: !exists}
		}
		return nil
	}
	if objectType == domain.RBACObjectSubnetPool {
		pool, exists := s.subnetPools[objectID]
		if !exists || !admin && pool.ProjectID != projectID {
			return &RBACSecurityGroupInvalidError{ID: objectID, ProjectID: projectID, Missing: !exists}
		}
		return nil
	}
	network, exists := s.networks[objectID]
	if !exists || !admin && !s.visibleNetwork(network, projectID) {
		return &NetworkNotFoundError{ID: objectID}
	}
	if !admin && network.ProjectID != projectID {
		return ErrRBACNetworkNotOwned
	}
	return nil
}

func (s *Service) reviseRBACObject(policy domain.RBACPolicy) {
	if policy.ObjectType == domain.RBACObjectNetwork {
		s.reviseNetwork(policy.ObjectID)
	}
}

func (s *Service) ensureRBACPolicyTargetReleasable(policy domain.RBACPolicy) error {
	if policy.ObjectType == domain.RBACObjectSecurityGroup {
		return s.ensureSecurityGroupTargetReleasable(policy)
	}
	if policy.ObjectType == domain.RBACObjectAddressGroup {
		return s.ensureAddressGroupTargetReleasable(policy)
	}
	if policy.ObjectType == domain.RBACObjectAddressScope || policy.ObjectType == domain.RBACObjectSubnetPool {
		return s.ensureIPAMTargetReleasable(policy)
	}
	if policy.ObjectType == domain.RBACObjectQoSPolicy {
		return s.ensureQoSPolicyTargetReleasable(policy)
	}
	if policy.Action == domain.RBACActionAccessExternal {
		return s.ensureExternalTargetReleasable(policy, "")
	}
	return s.ensureTargetReleasable(policy, s.networks[policy.ObjectID])
}

func (s *Service) reviseNetwork(networkID string) {
	if network, ok := s.networks[networkID]; ok {
		s.revise(&network.StandardAttributes)
		s.networks[networkID] = network
	}
}
