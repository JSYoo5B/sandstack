package identity

import (
	"maps"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const (
	listRoleAssignmentsAction        = "identity:list_role_assignments"
	listRoleAssignmentsForTreeAction = "identity:list_role_assignments_for_tree"
	systemScopeFilter                = "scope.system"
)

type RoleAssignmentQuery struct {
	RoleID         string
	UserID         string
	GroupID        string
	DomainID       string
	ProjectID      string
	System         string
	Inherited      *bool
	Effective      bool
	IncludeNames   bool
	IncludeSubtree bool
	Filters        map[string]string
}

func (q RoleAssignmentQuery) PolicyAction() string {
	if q.IncludeSubtree {
		return listRoleAssignmentsForTreeAction
	}
	return listRoleAssignmentsAction
}

func (q RoleAssignmentQuery) validate() error {
	inherited := q.Inherited != nil && *q.Inherited
	switch {
	case q.DomainID != "" && q.ProjectID != "":
		return ValidationError{Message: "Specify a domain or project, not both"}
	case q.DomainID != "" && q.System != "":
		return ValidationError{Message: "Specify system or domain, not both"}
	case q.ProjectID != "" && q.System != "":
		return ValidationError{Message: "Specify system or project, not both"}
	case q.UserID != "" && q.GroupID != "":
		return ValidationError{Message: "Specify a user or group, not both"}
	case q.Effective && q.GroupID != "":
		return ValidationError{Message: "Combining effective and group filter will always result in an empty list."}
	case q.Effective && inherited && q.DomainID != "":
		return ValidationError{Message: "Combining effective, domain and inherited filters will always result " +
			"in an empty list."}
	}
	return nil
}

func (q RoleAssignmentQuery) filter() domain.AssignmentFilter {
	return domain.AssignmentFilter{
		RoleID:         q.RoleID,
		UserID:         q.UserID,
		GroupID:        q.GroupID,
		System:         q.System == domain.SystemAll,
		DomainID:       q.DomainID,
		ProjectID:      q.ProjectID,
		IncludeSubtree: q.IncludeSubtree,
		Inherited:      q.Inherited,
	}
}

type NamedReference struct {
	Name       string
	DomainID   string
	DomainName string
}

type RoleAssignmentNames struct {
	Actor  NamedReference
	Target NamedReference
	Role   NamedReference
}

type ListedRoleAssignment struct {
	domain.EffectiveAssignment
	Names *RoleAssignmentNames
}

func (s *Service) ListRoleAssignments(token string, query RoleAssignmentQuery) ([]ListedRoleAssignment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.session(token)
	if err != nil {
		return nil, err
	}
	if err := s.authorizeRoleAssignments(current, query); err != nil {
		return nil, err
	}
	if query.IncludeSubtree && query.ProjectID == "" {
		return nil, ValidationError{Message: "scope.project.id must be specified if include_subtree is also specified"}
	}
	if err := query.validate(); err != nil {
		return nil, err
	}

	refs, err := s.roleAssignmentRefs(query)
	if err != nil {
		return nil, err
	}
	listed := make([]ListedRoleAssignment, 0, len(refs))
	for _, ref := range refs {
		assignment := ListedRoleAssignment{EffectiveAssignment: ref}
		if query.IncludeNames {
			names, err := s.roleAssignmentNames(ref)
			if err != nil {
				return nil, err
			}
			assignment.Names = &names
		}
		listed = append(listed, assignment)
	}
	if query.IncludeSubtree || current.domain == nil {
		return listed, nil
	}
	return s.inDomain(listed, current.domain.ID)
}

func (s *Service) authorizeRoleAssignments(current session, query RoleAssignmentQuery) error {
	filters := maps.Clone(query.Filters)
	if !query.IncludeSubtree {
		return s.enforce(current, PolicyRequest{
			Action: listRoleAssignmentsAction, Filters: filters, DomainTarget: true,
		})
	}
	delete(filters, systemScopeFilter)
	var target map[string]any
	if query.ProjectID != "" {
		project, found := s.resources.GetProject(query.ProjectID)
		if !found {
			return NotFoundError{Kind: "project", ID: query.ProjectID}
		}
		target = map[string]any{"project": ProjectTarget(project), "domain_id": nilIfEmpty(project.DomainID)}
	}
	return s.enforce(current, PolicyRequest{
		Action: listRoleAssignmentsForTreeAction, Filters: filters, Target: target,
	})
}

func (s *Service) roleAssignmentRefs(query RoleAssignmentQuery) ([]domain.EffectiveAssignment, error) {
	graph := s.assignmentGraph()
	if query.Effective {
		readsProject := query.ProjectID != "" && (query.Inherited == nil || *query.Inherited)
		if readsProject {
			if _, found := s.resources.GetProject(query.ProjectID); !found {
				return nil, NotFoundError{Kind: "project", ID: query.ProjectID}
			}
		}
		if query.UserID != "" {
			if _, found := s.resources.GetUser(query.UserID); !found {
				return nil, NotFoundError{Kind: "user", ID: query.UserID}
			}
		}
		return graph.Effective(query.filter()), nil
	}
	direct := graph.Direct(query.filter())
	refs := make([]domain.EffectiveAssignment, 0, len(direct))
	for _, assignment := range direct {
		refs = append(refs, domain.EffectiveAssignment{Assignment: assignment})
	}
	return refs, nil
}

func (s *Service) roleAssignmentNames(ref domain.EffectiveAssignment) (RoleAssignmentNames, error) {
	var names RoleAssignmentNames
	switch ref.ActorKind {
	case domain.ActorUser:
		if user, found := s.resources.GetUser(ref.ActorID); found {
			named, err := s.namedInDomain(user.Name, user.DomainID)
			if err != nil {
				return names, err
			}
			names.Actor = named
		}
	case domain.ActorGroup:
		if group, found := s.resources.GetGroup(ref.ActorID); found {
			named, err := s.namedInDomain(group.Name, group.DomainID)
			if err != nil {
				return names, err
			}
			names.Actor = named
		}
	}
	switch ref.TargetKind {
	case domain.TargetProject:
		project, found := s.resources.GetProject(ref.TargetID)
		if !found {
			return names, NotFoundError{Kind: "project", ID: ref.TargetID}
		}
		named, err := s.namedInDomain(project.Name, project.DomainID)
		if err != nil {
			return names, err
		}
		names.Target = named
	case domain.TargetDomain:
		record, found := s.resources.GetDomain(ref.TargetID)
		if !found {
			return names, NotFoundError{Kind: "domain", ID: ref.TargetID}
		}
		names.Target = NamedReference{Name: record.Name}
	}
	role, found := s.resources.GetRole(ref.RoleID)
	if !found {
		return names, NotFoundError{Kind: "role", ID: ref.RoleID}
	}
	names.Role = NamedReference{Name: role.Name}
	if role.DomainID != "" {
		named, err := s.namedInDomain(role.Name, role.DomainID)
		if err != nil {
			return names, err
		}
		names.Role = named
	}
	return names, nil
}

func (s *Service) namedInDomain(name, domainID string) (NamedReference, error) {
	record, found := s.resources.GetDomain(domainID)
	if !found {
		return NamedReference{}, NotFoundError{Kind: "domain", ID: domainID}
	}
	return NamedReference{Name: name, DomainID: domainID, DomainName: record.Name}, nil
}

func (s *Service) inDomain(listed []ListedRoleAssignment, domainID string) ([]ListedRoleAssignment, error) {
	kept := make([]ListedRoleAssignment, 0, len(listed))
	for _, assignment := range listed {
		switch assignment.TargetKind {
		case domain.TargetDomain:
			if assignment.TargetID == domainID {
				kept = append(kept, assignment)
			}
		case domain.TargetProject:
			project, found := s.resources.GetProject(assignment.TargetID)
			if !found {
				return nil, NotFoundError{Kind: "project", ID: assignment.TargetID}
			}
			if project.DomainID == domainID {
				kept = append(kept, assignment)
			}
		}
	}
	return kept, nil
}
