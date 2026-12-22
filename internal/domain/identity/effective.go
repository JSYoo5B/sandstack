package identity

import "slices"

type AssignmentGraph struct {
	Projects     []ProjectNode
	Roles        []RoleNode
	Implications []ImpliedRole
	Memberships  []Membership
	Assignments  []Assignment

	ExpiringMemberships []Membership
}

func (g AssignmentGraph) Direct(filter AssignmentFilter) []Assignment {
	var groupIDs []string
	if filter.GroupID != "" {
		groupIDs = []string{filter.GroupID}
	}
	var assignments []Assignment
	if !filter.System {
		assignments = g.query(assignmentQuery{
			roleID:     filter.RoleID,
			userID:     filter.UserID,
			groupIDs:   groupIDs,
			domainID:   filter.DomainID,
			projectIDs: g.projectsOfInterest(filter.ProjectID, g.subtreeFor(filter)),
			inherited:  filter.Inherited,
		})
	}
	if filter.System || (filter.ProjectID == "" && filter.DomainID == "") {
		for _, assignment := range g.Assignments {
			if !assignment.System() || (filter.RoleID != "" && assignment.RoleID != filter.RoleID) {
				continue
			}
			switch {
			case filter.UserID != "":
				if assignment.ActorKind != ActorUser || assignment.ActorID != filter.UserID {
					continue
				}
			case filter.GroupID != "":
				if assignment.ActorKind != ActorGroup || assignment.ActorID != filter.GroupID {
					continue
				}
			}
			assignments = append(assignments, assignment)
		}
	}
	return assignments
}

func (g AssignmentGraph) Effective(filter AssignmentFilter) []EffectiveAssignment {
	if filter.GroupID != "" || (filter.DomainID != "" && filter.Inherited != nil && *filter.Inherited) {
		return nil
	}
	if filter.ProjectID != "" {
		if _, found := g.project(filter.ProjectID); !found {
			return nil
		}
	}
	inherited := filter.Inherited
	if filter.DomainID != "" {
		direct := false
		inherited = &direct
	}
	subtree := g.subtreeFor(filter)

	refs := g.forActor(actorQuery{
		userID:    filter.UserID,
		groupIDs:  filter.SourceGroupIDs,
		projectID: filter.ProjectID,
		subtree:   subtree,
		domainID:  filter.DomainID,
		inherited: inherited,
	})
	if len(filter.SourceGroupIDs) == 0 && filter.UserID != "" {
		if groupIDs := g.groupIDsForUser(filter.UserID); len(groupIDs) > 0 {
			refs = append(refs, g.forActor(actorQuery{
				groupIDs:  groupIDs,
				projectID: filter.ProjectID,
				subtree:   subtree,
				domainID:  filter.DomainID,
				inherited: inherited,
			})...)
		}
	}

	expandGroups := len(filter.SourceGroupIDs) == 0
	var expanded []EffectiveAssignment
	for _, ref := range refs {
		expanded = append(expanded, g.expand(
			EffectiveAssignment{Assignment: ref}, filter.UserID, filter.ProjectID, subtree, expandGroups,
		)...)
	}
	expanded = g.addImplied(expanded)
	if !filter.KeepDomainRoles {
		expanded = slices.DeleteFunc(expanded, func(ref EffectiveAssignment) bool {
			return !g.globalRole(ref.RoleID)
		})
	}
	if filter.RoleID != "" {
		expanded = slices.DeleteFunc(expanded, func(ref EffectiveAssignment) bool {
			return ref.RoleID != filter.RoleID
		})
	}
	return expanded
}

func (g AssignmentGraph) ProjectRoleIDs(userID, projectID string) []string {
	if userID == "" || projectID == "" {
		return nil
	}
	return roleIDs(g.Effective(AssignmentFilter{UserID: userID, ProjectID: projectID}))
}

func (g AssignmentGraph) DomainRoleIDs(userID, domainID string) []string {
	if userID == "" || domainID == "" {
		return nil
	}
	return roleIDs(g.Effective(AssignmentFilter{UserID: userID, DomainID: domainID}))
}

func (g AssignmentGraph) SystemRoleIDs(userID string) []string {
	if userID == "" {
		return nil
	}
	var refs []EffectiveAssignment
	for _, groupID := range g.groupIDsForUser(userID) {
		for _, assignment := range g.Assignments {
			if assignment.System() && assignment.ActorKind == ActorGroup && assignment.ActorID == groupID {
				refs = append(refs, EffectiveAssignment{Assignment: assignment})
			}
		}
	}
	for _, assignment := range g.Assignments {
		if assignment.System() && assignment.ActorKind == ActorUser && assignment.ActorID == userID {
			refs = append(refs, EffectiveAssignment{Assignment: assignment})
		}
	}
	return roleIDs(g.addImplied(refs))
}

func (g AssignmentGraph) ProjectIDsForUser(userID string) []string {
	if userID == "" {
		return nil
	}
	var ids []string
	for _, ref := range g.Effective(AssignmentFilter{UserID: userID}) {
		if ref.TargetKind == TargetProject && !slices.Contains(ids, ref.TargetID) {
			ids = append(ids, ref.TargetID)
		}
	}
	return ids
}

func (g AssignmentGraph) DomainIDsForUser(userID string) []string {
	if userID == "" {
		return nil
	}
	var ids []string
	for _, ref := range g.Effective(AssignmentFilter{UserID: userID}) {
		if ref.TargetKind == TargetDomain && !slices.Contains(ids, ref.TargetID) {
			ids = append(ids, ref.TargetID)
		}
	}
	return ids
}

func roleIDs(refs []EffectiveAssignment) []string {
	var ids []string
	for _, ref := range refs {
		if !slices.Contains(ids, ref.RoleID) {
			ids = append(ids, ref.RoleID)
		}
	}
	return ids
}

type assignmentQuery struct {
	roleID     string
	userID     string
	groupIDs   []string
	domainID   string
	projectIDs []string
	inherited  *bool
}

func (g AssignmentGraph) query(q assignmentQuery) []Assignment {
	var actorKind ActorKind
	switch {
	case q.userID != "":
		actorKind = ActorUser
	case len(q.groupIDs) > 0:
		actorKind = ActorGroup
	}
	var actors []string
	switch {
	case len(q.groupIDs) > 0:
		actors = q.groupIDs
	case q.userID != "":
		actors = []string{q.userID}
	}
	var targetKind TargetKind
	var targets []string
	switch {
	case len(q.projectIDs) > 0:
		targetKind, targets = TargetProject, q.projectIDs
	case q.domainID != "":
		targetKind, targets = TargetDomain, []string{q.domainID}
	}

	var matches []Assignment
	for _, assignment := range g.Assignments {
		switch {
		case assignment.System(),
			q.roleID != "" && assignment.RoleID != q.roleID,
			actorKind != "" && assignment.ActorKind != actorKind,
			actors != nil && !slices.Contains(actors, assignment.ActorID),
			targetKind != "" && assignment.TargetKind != targetKind,
			targets != nil && !slices.Contains(targets, assignment.TargetID),
			q.inherited != nil && assignment.Inherited != *q.inherited:
			continue
		}
		matches = append(matches, assignment)
	}
	return matches
}

type actorQuery struct {
	userID    string
	groupIDs  []string
	projectID string
	subtree   []string
	domainID  string
	inherited *bool
}

func (g AssignmentGraph) forActor(q actorQuery) []Assignment {
	interest := g.projectsOfInterest(q.projectID, q.subtree)
	var refs []Assignment
	if q.inherited == nil || !*q.inherited {
		direct := false
		refs = g.query(assignmentQuery{
			userID: q.userID, groupIDs: q.groupIDs, domainID: q.domainID, projectIDs: interest, inherited: &direct,
		})
	}
	if q.inherited != nil && !*q.inherited {
		return refs
	}
	inherited := true
	if q.projectID == "" {
		return append(refs, g.query(assignmentQuery{
			userID: q.userID, groupIDs: q.groupIDs, inherited: &inherited,
		})...)
	}
	if project, _ := g.project(q.projectID); project.DomainID != "" {
		refs = append(refs, g.query(assignmentQuery{
			userID: q.userID, groupIDs: q.groupIDs, domainID: project.DomainID, inherited: &inherited,
		})...)
	}
	sources := g.parentIDs(q.projectID)
	if len(q.subtree) > 0 {
		sources = append(sources, interest...)
	}
	if len(sources) > 0 {
		refs = append(refs, g.query(assignmentQuery{
			userID: q.userID, groupIDs: q.groupIDs, projectIDs: sources, inherited: &inherited,
		})...)
	}
	return refs
}

func (g AssignmentGraph) expand(
	ref EffectiveAssignment, userID, projectID string, subtree []string, expandGroups bool,
) []EffectiveAssignment {
	if ref.Inherited {
		return g.expandInherited(ref, userID, projectID, subtree, expandGroups)
	}
	if ref.ActorKind == ActorGroup && expandGroups {
		return g.expandGroup(ref, userID)
	}
	return []EffectiveAssignment{ref}
}

func (g AssignmentGraph) expandGroup(ref EffectiveAssignment, userID string) []EffectiveAssignment {
	members := []string{userID}
	if userID == "" {
		members = g.memberIDs(ref.ActorID)
	}
	refs := make([]EffectiveAssignment, 0, len(members))
	for _, member := range members {
		expanded := ref
		expanded.Indirect.GroupID = ref.ActorID
		expanded.ActorKind, expanded.ActorID = ActorUser, member
		refs = append(refs, expanded)
	}
	return refs
}

func (g AssignmentGraph) expandInherited(
	ref EffectiveAssignment, userID, projectID string, subtree []string, expandGroups bool,
) []EffectiveAssignment {
	var projectIDs []string
	switch {
	case projectID != "":
		projectIDs = []string{projectID}
		if len(subtree) > 0 {
			projectIDs = append(projectIDs, subtree...)
			if ref.TargetKind == TargetProject && slices.Contains(projectIDs, ref.TargetID) {
				projectIDs = g.subtreeIDs(ref.TargetID)
			}
		}
	case ref.TargetKind == TargetDomain:
		projectIDs = g.projectIDsInDomain(ref.TargetID)
	default:
		projectIDs = g.subtreeIDs(ref.TargetID)
	}

	sources := []EffectiveAssignment{ref}
	if ref.ActorKind == ActorGroup && expandGroups {
		sources = g.expandGroup(ref, userID)
	}
	var refs []EffectiveAssignment
	for _, source := range sources {
		for _, id := range projectIDs {
			refs = append(refs, inheritedTo(source, id))
		}
	}
	return refs
}

func inheritedTo(ref EffectiveAssignment, projectID string) EffectiveAssignment {
	if ref.TargetKind == TargetProject {
		ref.Indirect.ProjectID = ref.TargetID
	} else {
		ref.Indirect.DomainID = ref.TargetID
	}
	ref.TargetKind, ref.TargetID, ref.Inherited = TargetProject, projectID, false
	return ref
}

func (g AssignmentGraph) addImplied(refs []EffectiveAssignment) []EffectiveAssignment {
	results := slices.Clone(refs)
	pending := slices.Clone(refs)
	var checked []EffectiveAssignment
	for len(pending) > 0 {
		next := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		checked = append(checked, next)
		for _, implication := range g.Implications {
			if implication.PriorRoleID != next.RoleID {
				continue
			}
			implied := next
			implied.RoleID = implication.ImpliedRoleID
			implied.Indirect.RoleID = next.RoleID
			if slices.Contains(checked, implied) {
				continue
			}
			results = append(results, implied)
			pending = append(pending, implied)
		}
	}
	return results
}

func (g AssignmentGraph) globalRole(roleID string) bool {
	i := slices.IndexFunc(g.Roles, func(role RoleNode) bool { return role.ID == roleID })
	return i >= 0 && g.Roles[i].DomainID == ""
}

func (g AssignmentGraph) subtreeFor(filter AssignmentFilter) []string {
	if filter.ProjectID == "" || !filter.IncludeSubtree {
		return nil
	}
	return g.subtreeIDs(filter.ProjectID)
}

func (g AssignmentGraph) projectsOfInterest(projectID string, subtree []string) []string {
	if projectID == "" {
		return nil
	}
	return append(slices.Clone(subtree), projectID)
}

func (g AssignmentGraph) project(id string) (ProjectNode, bool) {
	i := slices.IndexFunc(g.Projects, func(project ProjectNode) bool { return project.ID == id })
	if i < 0 {
		return ProjectNode{}, false
	}
	return g.Projects[i], true
}

func (g AssignmentGraph) parentIDs(projectID string) []string {
	var parents []string
	examined := map[string]bool{}
	current, found := g.project(projectID)
	for found && current.ParentID != "" && !examined[current.ID] {
		examined[current.ID] = true
		parents = append(parents, current.ParentID)
		current, found = g.project(current.ParentID)
	}
	return parents
}

func (g AssignmentGraph) subtreeIDs(projectID string) []string {
	var subtree []string
	examined := map[string]bool{projectID: true}
	level := []string{projectID}
	for len(level) > 0 {
		var next []string
		for _, project := range g.Projects {
			if slices.Contains(level, project.ParentID) && !examined[project.ID] {
				examined[project.ID] = true
				next = append(next, project.ID)
			}
		}
		subtree = append(subtree, next...)
		level = next
	}
	return subtree
}

func (g AssignmentGraph) projectIDsInDomain(domainID string) []string {
	var ids []string
	for _, project := range g.Projects {
		if project.DomainID == domainID && !project.IsDomain {
			ids = append(ids, project.ID)
		}
	}
	return ids
}

func (g AssignmentGraph) groupIDsForUser(userID string) []string {
	var ids []string
	for _, membership := range g.Memberships {
		if membership.UserID == userID {
			ids = append(ids, membership.GroupID)
		}
	}
	for _, membership := range g.ExpiringMemberships {
		if membership.UserID == userID && !slices.Contains(ids, membership.GroupID) {
			ids = append(ids, membership.GroupID)
		}
	}
	return ids
}

func (g AssignmentGraph) memberIDs(groupID string) []string {
	var ids []string
	for _, membership := range g.Memberships {
		if membership.GroupID == groupID {
			ids = append(ids, membership.UserID)
		}
	}
	return ids
}
