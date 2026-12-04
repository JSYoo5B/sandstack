package identity

import (
	"slices"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func (s *Service) GetRole(token, roleID string) (domain.RoleRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return domain.RoleRecord{}, err
	}
	role, found := s.resources.GetRole(roleID)
	if !found {
		return domain.RoleRecord{}, NotFoundError{Kind: "role", ID: roleID}
	}
	if err := s.enforce(current, PolicyRequest{
		Action:     "identity:get_role",
		PathParams: map[string]string{"role_id": roleID},
		Target:     map[string]any{"role": RoleTarget(role)},
	}); err != nil {
		return domain.RoleRecord{}, err
	}
	return role, ErrNotImplemented
}

type ProjectUserGrant struct {
	ProjectID string
	UserID    string
	RoleID    string
}

func (g ProjectUserGrant) assignment() domain.Assignment {
	return domain.Assignment{
		RoleID: g.RoleID, ActorKind: domain.ActorUser, ActorID: g.UserID,
		TargetKind: domain.TargetProject, TargetID: g.ProjectID,
	}
}

func (g ProjectUserGrant) pathParams() map[string]string {
	return map[string]string{"project_id": g.ProjectID, "user_id": g.UserID, "role_id": g.RoleID}
}

func (s *Service) CreateProjectUserGrant(token string, grant ProjectUserGrant) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return err
	}
	target, role, project, err := s.grantTarget(grant, false)
	if err != nil {
		return err
	}
	if err := s.enforce(current, PolicyRequest{
		Action: "identity:create_grant", PathParams: grant.pathParams(), Target: target,
	}); err != nil {
		return err
	}
	if role.DomainID != "" && project.DomainID != role.DomainID {
		return RefusedError{Message: "Project " + grant.ProjectID + " must be in the same domain as the role " +
			grant.RoleID + " being assigned."}
	}
	s.resources.AddAssignment(grant.assignment())
	return nil
}

func (s *Service) DeleteProjectUserGrant(token string, grant ProjectUserGrant) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return err
	}
	target, _, _, err := s.grantTarget(grant, true)
	if err != nil {
		return err
	}
	if err := s.enforce(current, PolicyRequest{
		Action: "identity:revoke_grant", PathParams: grant.pathParams(), Target: target,
	}); err != nil {
		return err
	}
	if !s.resources.RemoveAssignment(grant.assignment()) {
		return NotFoundError{
			Kind: "role assignment with role",
			ID: grant.RoleID + ", user or group: " + grant.UserID + ", project, domain, or system: " +
				grant.ProjectID,
		}
	}
	for _, credential := range s.credentials.List(grant.UserID, "") {
		if credential.ProjectID == grant.ProjectID {
			s.credentials.Remove(credential.ID)
		}
	}
	return nil
}

func (s *Service) grantTarget(
	grant ProjectUserGrant, allowMissingUser bool,
) (map[string]any, domain.RoleRecord, domain.ProjectRecord, error) {
	target := map[string]any{}
	role, found := s.resources.GetRole(grant.RoleID)
	if !found {
		return nil, domain.RoleRecord{}, domain.ProjectRecord{}, NotFoundError{Kind: "role", ID: grant.RoleID}
	}
	target["role"] = RoleTarget(role)
	if user, found := s.resources.GetUser(grant.UserID); found {
		target["user"] = UserTarget(user)
	} else if !allowMissingUser {
		return nil, domain.RoleRecord{}, domain.ProjectRecord{}, NotFoundError{Kind: "user", ID: grant.UserID}
	}
	project, found := s.resources.GetProject(grant.ProjectID)
	if !found {
		return nil, domain.RoleRecord{}, domain.ProjectRecord{}, NotFoundError{Kind: "project", ID: grant.ProjectID}
	}
	target["project"] = ProjectTarget(project)
	return target, role, project, nil
}

// credentialRoles runs with the service mutex held.
func (s *Service) credentialRoles(current session, selectors []domain.Selector) ([]domain.Role, error) {
	granted := current.roles
	if len(selectors) == 0 {
		return slices.Clone(granted), nil
	}
	var requested []string
	for _, selector := range selectors {
		if selector.ID != "" {
			requested = append(requested, selector.ID)
			continue
		}
		role, found := s.resources.FindRole("", selector.Name)
		if !found {
			return nil, UnknownRoleError{Name: selector.Name}
		}
		requested = append(requested, role.ID)
	}
	var roles []domain.Role
	for _, id := range s.impliedRoleIDs(requested) {
		i := slices.IndexFunc(granted, func(role domain.Role) bool { return role.ID == id })
		if i < 0 {
			return nil, ErrUnassignedRole
		}
		roles = append(roles, granted[i])
	}
	return roles, nil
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
