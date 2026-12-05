package identity

import domain "github.com/JSYoo5B/sandstack/internal/domain/identity"

type GrantOperation string

const (
	GrantList   GrantOperation = "list"
	GrantCheck  GrantOperation = "check"
	GrantCreate GrantOperation = "create"
	GrantRevoke GrantOperation = "revoke"
)

type Grant struct {
	RoleID    string
	UserID    string
	GroupID   string
	ProjectID string
	DomainID  string
	System    bool
	Inherited bool
}

func (g Grant) PolicyAction(operation GrantOperation) string {
	if !g.System {
		switch operation {
		case GrantList:
			return "identity:list_grants"
		case GrantCheck:
			return "identity:check_grant"
		case GrantCreate:
			return "identity:create_grant"
		default:
			return "identity:revoke_grant"
		}
	}
	actor := "user"
	if g.UserID == "" {
		actor = "group"
	}
	switch operation {
	case GrantList:
		return "identity:list_system_grants_for_" + actor
	case GrantCheck:
		return "identity:check_system_grant_for_" + actor
	case GrantCreate:
		return "identity:create_system_grant_for_" + actor
	default:
		return "identity:revoke_system_grant_for_" + actor
	}
}

func (g Grant) assignment(roleID string) domain.Assignment {
	assignment := domain.Assignment{RoleID: roleID, ActorKind: domain.ActorUser, ActorID: g.UserID,
		Inherited: g.Inherited}
	if g.UserID == "" {
		assignment.ActorKind, assignment.ActorID = domain.ActorGroup, g.GroupID
	}
	switch {
	case g.System:
		assignment.TargetKind, assignment.TargetID = domain.TargetSystem, domain.SystemAll
	case g.DomainID != "":
		assignment.TargetKind, assignment.TargetID = domain.TargetDomain, g.DomainID
	default:
		assignment.TargetKind, assignment.TargetID = domain.TargetProject, g.ProjectID
	}
	return assignment
}

func (g Grant) pathParams() map[string]string {
	params := map[string]string{}
	set := func(key, value string) {
		if value != "" {
			params[key] = value
		}
	}
	set("role_id", g.RoleID)
	set("user_id", g.UserID)
	set("group_id", g.GroupID)
	set("project_id", g.ProjectID)
	set("domain_id", g.DomainID)
	return params
}

func (g Grant) assignmentNotFound() NotFoundError {
	assignment := g.assignment(g.RoleID)
	target := assignment.TargetID
	if g.System {
		target = "system"
	}
	return NotFoundError{
		Kind: "role assignment with role",
		ID:   g.RoleID + ", user or group: " + assignment.ActorID + ", project, domain, or system: " + target,
	}
}

func (s *Service) ListGrants(token string, grant Grant) ([]domain.RoleRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorizeGrant(token, GrantList, grant); err != nil {
		return nil, err
	}
	if !grant.System {
		if err := s.requireGrantTarget(grant); err != nil {
			return nil, err
		}
	}
	actor := grant.assignment("")
	assigned := map[string]bool{}
	for _, assignment := range s.resources.AssignmentGraph().Assignments {
		if assignment.ActorID == actor.ActorID && assignment.TargetID == actor.TargetID &&
			assignment.System() == actor.System() && assignment.Inherited == grant.Inherited {
			assigned[assignment.RoleID] = true
		}
	}
	roles := []domain.RoleRecord{}
	for _, role := range s.resources.ListRoles() {
		if assigned[role.ID] {
			roles = append(roles, role)
		}
	}
	return roles, nil
}

func (s *Service) CheckGrant(token string, grant Grant) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorizeGrant(token, GrantCheck, grant); err != nil {
		return err
	}
	if !grant.System {
		if _, err := s.grantRole(grant.RoleID); err != nil {
			return err
		}
		if err := s.requireGrantTarget(grant); err != nil {
			return err
		}
	}
	if !s.resources.HasAssignment(grant.assignment(grant.RoleID)) {
		return grant.assignmentNotFound()
	}
	return nil
}

func (s *Service) CreateGrant(token string, grant Grant) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorizeGrant(token, GrantCreate, grant); err != nil {
		return err
	}
	role, err := s.grantRole(grant.RoleID)
	if err != nil {
		return err
	}
	switch {
	case grant.System:
		if role.DomainID != "" {
			return ValidationError{Message: "Role " + role.ID + " is a domain-specific role. Unable to use " +
				"a domain-specific role in a system assignment."}
		}
	case grant.DomainID != "":
		if _, found := s.resources.GetDomain(grant.DomainID); !found {
			return NotFoundError{Kind: "domain", ID: grant.DomainID}
		}
		if role.DomainID != "" && role.DomainID != grant.DomainID {
			return domainSpecificRoleMismatch(role.ID, "Domain", grant.DomainID)
		}
	default:
		project, found := s.resources.GetProject(grant.ProjectID)
		if !found {
			return NotFoundError{Kind: "project", ID: grant.ProjectID}
		}
		if role.DomainID != "" && project.DomainID != role.DomainID {
			return domainSpecificRoleMismatch(role.ID, "Project", grant.ProjectID)
		}
	}
	s.resources.AddAssignment(grant.assignment(role.ID))
	return nil
}

func (s *Service) RevokeGrant(token string, grant Grant) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.authorizeGrant(token, GrantRevoke, grant); err != nil {
		return err
	}
	if grant.System {
		if !s.resources.RemoveAssignment(grant.assignment(grant.RoleID)) {
			return grant.assignmentNotFound()
		}
		return nil
	}
	if _, err := s.grantRole(grant.RoleID); err != nil {
		return err
	}
	assignment := grant.assignment(grant.RoleID)
	if !s.resources.HasAssignment(assignment) {
		return grant.assignmentNotFound()
	}
	if err := s.requireGrantTarget(grant); err != nil {
		return err
	}
	s.resources.RemoveAssignment(assignment)
	return nil
}

func domainSpecificRoleMismatch(roleID, targetType, targetID string) RefusedError {
	return RefusedError{Message: targetType + " " + targetID + " must be in the same domain as the role " +
		roleID + " being assigned."}
}

// authorizeGrant runs with the service mutex held.
func (s *Service) authorizeGrant(token string, operation GrantOperation, grant Grant) error {
	current, err := s.session(token)
	if err != nil {
		return err
	}
	target, err := s.grantPolicyTarget(operation, grant)
	if err != nil {
		return err
	}
	return s.enforce(current, PolicyRequest{
		Action: grant.PolicyAction(operation), PathParams: grant.pathParams(), Target: target,
	})
}

func (s *Service) grantPolicyTarget(operation GrantOperation, grant Grant) (map[string]any, error) {
	lenient := grant.Inherited
	allowMissingActor := lenient || operation == GrantRevoke
	target := map[string]any{}
	addRole := func() error {
		if grant.RoleID == "" {
			return nil
		}
		role, found := s.resources.GetRole(grant.RoleID)
		switch {
		case found:
			target["role"] = RoleTarget(role)
		case !lenient:
			return NotFoundError{Kind: "role", ID: grant.RoleID}
		}
		return nil
	}
	addActor := func() error {
		if grant.UserID != "" {
			user, found := s.resources.GetUser(grant.UserID)
			switch {
			case found:
				target["user"] = UserTarget(user)
			case !allowMissingActor:
				return NotFoundError{Kind: "user", ID: grant.UserID}
			}
			return nil
		}
		group, found := s.resources.GetGroup(grant.GroupID)
		switch {
		case found:
			target["group"] = GroupTarget(group)
		case !allowMissingActor:
			return NotFoundError{Kind: "group", ID: grant.GroupID}
		}
		return nil
	}
	addScope := func() error {
		switch {
		case grant.System:
		case grant.DomainID != "":
			record, found := s.resources.GetDomain(grant.DomainID)
			switch {
			case found:
				target["domain"] = DomainTarget(record)
			case !lenient:
				return NotFoundError{Kind: "domain", ID: grant.DomainID}
			}
		default:
			project, found := s.resources.GetProject(grant.ProjectID)
			switch {
			case found:
				target["project"] = ProjectTarget(project)
			case !lenient:
				return NotFoundError{Kind: "project", ID: grant.ProjectID}
			}
		}
		return nil
	}
	steps := []func() error{addRole, addActor, addScope}
	if grant.DomainID != "" && !grant.Inherited {
		steps = []func() error{addScope, addRole, addActor}
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return nil, err
		}
	}
	return target, nil
}

func (s *Service) grantRole(roleID string) (domain.RoleRecord, error) {
	role, found := s.resources.GetRole(roleID)
	if !found {
		return domain.RoleRecord{}, NotFoundError{Kind: "role", ID: roleID}
	}
	return role, nil
}

func (s *Service) requireGrantTarget(grant Grant) error {
	if grant.DomainID != "" {
		if _, found := s.resources.GetDomain(grant.DomainID); !found {
			return NotFoundError{Kind: "domain", ID: grant.DomainID}
		}
		return nil
	}
	if _, found := s.resources.GetProject(grant.ProjectID); !found {
		return NotFoundError{Kind: "project", ID: grant.ProjectID}
	}
	return nil
}
