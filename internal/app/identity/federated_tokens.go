package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const mappedAuthMethod = "mapped"

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/os_federation.py#L517-L557
func (s *Service) IssueFederatedToken(
	idpID, protocolID string, assertion map[string]any,
) (domain.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if protocolID != mappedAuthMethod {
		return domain.Token{}, AuthenticationError{Message: "Attempted to authenticate with an unsupported method."}
	}
	result, err := s.authenticateFederatedUserLocked(idpID, protocolID, assertion)
	if err != nil {
		return domain.Token{}, err
	}
	methods := []string{protocolID}
	if err := s.checkUserMFA(result.User.ID, methods); err != nil {
		return domain.Token{}, err
	}
	scope := domain.TokenRecord{}
	if result.IdentityProviderID != "" {
		scope.Federation = &domain.TokenFederation{
			IdentityProviderID: idpID, ProtocolID: protocolID, GroupIDs: result.GroupIDs,
		}
	} else {
		scope = s.defaultScope(result.User)
	}
	return s.issue(issuance{userID: result.User.ID, methods: methods, scope: scope})
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/auth/plugins/mapped.py#L72-L118
func (s *Service) prepareFederatedRescope(proof session) (authenticationProof, error) {
	federation := proof.record.Federation
	provider, err := s.enabledIdentityProvider(federation.IdentityProviderID)
	if err != nil {
		return authenticationProof{}, err
	}
	protocol, found := s.resources.GetProtocol(provider.ID, federation.ProtocolID)
	if !found {
		return authenticationProof{}, protocolMissing(provider.ID, federation.ProtocolID)
	}
	mapping, err := s.mapping(protocol.MappingID)
	if err != nil {
		return authenticationProof{}, err
	}
	for _, id := range federation.GroupIDs {
		if _, found := s.resources.GetGroup(id); !found {
			return authenticationProof{}, MappedGroupNotFoundError{GroupID: id, MappingID: mapping.ID}
		}
	}
	rescope := tokenProof(proof)
	rescope.federation = federation
	return rescope, nil
}

func (c session) federatedRoles() bool {
	return c.record.Federation != nil && !c.record.Unscoped() && !c.record.System &&
		c.trust == nil && c.oauth1 == nil
}

func (s *Service) tokenGraph(record domain.TokenRecord) domain.AssignmentGraph {
	graph := s.assignmentGraph()
	if record.Federation == nil {
		return graph
	}
	for _, id := range record.Federation.GroupIDs {
		graph.ExpiringMemberships = append(graph.ExpiringMemberships,
			domain.Membership{GroupID: id, UserID: record.UserID})
	}
	return graph
}

func (s *Service) systemGrants(record domain.TokenRecord) []domain.Assignment {
	graph := s.assignmentGraph()
	var grants []domain.Assignment
	if record.Federation != nil {
		for _, id := range record.Federation.GroupIDs {
			grants = append(grants, graph.Direct(domain.AssignmentFilter{GroupID: id, System: true})...)
		}
	}
	return append(grants, graph.Direct(domain.AssignmentFilter{UserID: record.UserID, System: true})...)
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/models/token_model.py#L353-L404
func (s *Service) federatedRoleIDs(record domain.TokenRecord) []string {
	var ids []string
	add := func(id string) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	for _, grant := range s.systemGrants(record) {
		add(grant.RoleID)
	}
	graph := s.tokenGraph(record)
	var scoped []string
	if record.DomainID != "" {
		scoped = graph.DomainRoleIDs(record.UserID, record.DomainID)
	} else {
		scoped = graph.ProjectRoleIDs(record.UserID, record.ProjectID)
	}
	for _, id := range scoped {
		add(id)
	}
	return ids
}
