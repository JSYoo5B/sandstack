package identity

import (
	"maps"
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *Service) WithRoleImplications(implications domain.RoleImplications) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.roleImplications = maps.Clone(implications)
	return s
}

// tokenRoles runs with the service mutex held.
func (s *Service) tokenRoles(assigned domain.Role, credential *domain.ApplicationCredential) []domain.Role {
	effective := s.roleImplications.Effective(assigned)
	if credential == nil {
		return effective
	}
	roles := make([]domain.Role, 0, len(credential.Roles))
	for _, role := range credential.Roles {
		if slices.ContainsFunc(effective, sameRole(role)) {
			roles = append(roles, role)
		}
	}
	return roles
}

// credentialRoles runs with the service mutex held.
func (s *Service) credentialRoles(current session, known domain.Role, selectors []domain.Selector) ([]domain.Role, error) {
	granted := s.tokenRoles(current.role, current.credential)
	if len(selectors) == 0 {
		return granted, nil
	}
	knownRoles := s.knownRoles(known)
	var requested []domain.Role
	for _, selector := range selectors {
		if selector.ID != "" {
			requested = append(requested, domain.Role{ID: selector.ID})
			continue
		}
		i := slices.IndexFunc(knownRoles, func(role domain.Role) bool { return role.Name == selector.Name })
		if i < 0 {
			return nil, UnknownRoleError{Name: selector.Name}
		}
		requested = append(requested, knownRoles[i])
	}
	roles := s.roleImplications.Effective(requested...)
	for i, role := range roles {
		j := slices.IndexFunc(granted, sameRole(role))
		if j < 0 {
			return nil, ErrUnassignedRole
		}
		roles[i] = granted[j]
	}
	return roles, nil
}

func sameRole(role domain.Role) func(domain.Role) bool {
	return func(candidate domain.Role) bool { return candidate.ID == role.ID }
}

func (s *Service) WithRoles(roles ...domain.Role) *Service {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.roles = slices.Clone(roles)
	return s
}

func (s *Service) GetRole(token, roleID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return err
	}
	owner, _ := s.accountForUserID(current.userID)
	if !slices.ContainsFunc(s.knownRoles(owner.fixture.Role), sameRole(domain.Role{ID: roleID})) {
		return ErrRoleNotFound
	}
	return ErrForbidden
}

// knownRoles runs with the service mutex held.
func (s *Service) knownRoles(assigned domain.Role) []domain.Role {
	return append(s.roleImplications.Effective(assigned), s.roles...)
}
