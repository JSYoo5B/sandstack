package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type ProjectUserGrant struct {
	ProjectID string
	UserID    string
	RoleID    string
}

func (g ProjectUserGrant) grant() Grant {
	return Grant{ProjectID: g.ProjectID, UserID: g.UserID, RoleID: g.RoleID}
}

func (s *Service) CreateProjectUserGrant(token string, grant ProjectUserGrant) error {
	return s.CreateGrant(token, grant.grant())
}

func (s *Service) DeleteProjectUserGrant(token string, grant ProjectUserGrant) error {
	return s.RevokeGrant(token, grant.grant())
}

// credentialRoles runs with the service mutex held.
func (s *Service) credentialRoles(current session, selectors []domain.Selector) ([]domain.Role, bool, error) {
	granted := current.roles
	if len(selectors) == 0 {
		return slices.Clone(granted), false, nil
	}
	var requested []string
	for _, selector := range selectors {
		if selector.ID != "" {
			requested = append(requested, selector.ID)
			continue
		}
		id, err := s.uniqueRoleID(selector.Name)
		if err != nil {
			return nil, false, err
		}
		requested = append(requested, id)
	}
	var roles []domain.Role
	for _, id := range s.impliedRoleIDs(requested) {
		i := slices.IndexFunc(granted, func(role domain.Role) bool { return role.ID == id })
		if i < 0 {
			return nil, false, ErrUnassignedRole
		}
		roles = append(roles, granted[i])
	}
	return roles, repeatsValue(requested), nil
}

func (s *Service) impliedRoleIDs(ids []string) []string {
	var expanded []string
	pending := slices.Clone(ids)
	for len(pending) > 0 {
		id := pending[0]
		pending = pending[1:]
		if slices.Contains(expanded, id) {
			continue
		}
		expanded = append(expanded, id)
		for _, implication := range s.resources.ListImpliedRoles(id) {
			pending = append(pending, implication.ImpliedRoleID)
		}
	}
	return expanded
}
