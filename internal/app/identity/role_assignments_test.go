package identity_test

import (
	"testing"

	"github.com/stretchr/testify/suite"

	app "github.com/JSYoo5B/sandstack/internal/app/identity"
	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type roleAssignmentSuite struct {
	grantSuite
}

func TestRoleAssignments(t *testing.T) {
	suite.Run(t, new(roleAssignmentSuite))
}

func (s *roleAssignmentSuite) grant(grant app.Grant) {
	s.Require().NoError(s.service.CreateGrant(s.admin, grant))
}

func (s *roleAssignmentSuite) list(token string, query app.RoleAssignmentQuery) []domain.EffectiveAssignment {
	listed, err := s.service.ListRoleAssignments(token, query)
	s.Require().NoError(err)
	refs := make([]domain.EffectiveAssignment, 0, len(listed))
	for _, assignment := range listed {
		refs = append(refs, assignment.EffectiveAssignment)
	}
	return refs
}

func userOn(kind domain.TargetKind, target, user, role string) domain.EffectiveAssignment {
	return domain.EffectiveAssignment{Assignment: domain.Assignment{
		RoleID: role, ActorKind: domain.ActorUser, ActorID: user, TargetKind: kind, TargetID: target,
	}}
}

func groupOn(kind domain.TargetKind, target, group, role string) domain.EffectiveAssignment {
	return domain.EffectiveAssignment{Assignment: domain.Assignment{
		RoleID: role, ActorKind: domain.ActorGroup, ActorID: group, TargetKind: kind, TargetID: target,
	}}
}

func inherited(ref domain.EffectiveAssignment) domain.EffectiveAssignment {
	ref.Inherited = true
	return ref
}

func (s *roleAssignmentSuite) TestDirectAssignmentsMatchEveryFilter() {
	domainID := s.createDomain("listed-domain")
	project := s.createProject("listed-project", domainID)
	user := s.createUser("listed-user", domainID)
	group := s.createGroup("listed-group", domainID)
	s.grant(app.Grant{ProjectID: project, UserID: user, RoleID: app.MemberRoleID})
	s.grant(app.Grant{DomainID: domainID, GroupID: group, RoleID: app.ReaderRoleID})
	s.grant(app.Grant{DomainID: domainID, UserID: user, RoleID: app.ReaderRoleID, Inherited: true})
	s.grant(app.Grant{System: true, UserID: user, RoleID: app.ReaderRoleID})
	projectGrant := userOn(domain.TargetProject, project, user, app.MemberRoleID)
	domainGrant := groupOn(domain.TargetDomain, domainID, group, app.ReaderRoleID)
	inheritedGrant := inherited(userOn(domain.TargetDomain, domainID, user, app.ReaderRoleID))
	systemGrant := userOn(domain.TargetSystem, domain.SystemAll, user, app.ReaderRoleID)
	directOnly, inheritedOnly := false, true

	byUser := s.list(s.admin, app.RoleAssignmentQuery{UserID: user})
	byGroup := s.list(s.admin, app.RoleAssignmentQuery{GroupID: group})
	byProject := s.list(s.admin, app.RoleAssignmentQuery{ProjectID: project})
	byDomain := s.list(s.admin, app.RoleAssignmentQuery{DomainID: domainID})
	byInherited := s.list(s.admin, app.RoleAssignmentQuery{UserID: user, Inherited: &inheritedOnly})
	byDirect := s.list(s.admin, app.RoleAssignmentQuery{DomainID: domainID, Inherited: &directOnly})
	bySystem := s.list(s.admin, app.RoleAssignmentQuery{UserID: user, System: "all"})
	ignoredSystem := s.list(s.admin, app.RoleAssignmentQuery{UserID: user, System: "everything"})
	byRole := s.list(s.admin, app.RoleAssignmentQuery{UserID: user, RoleID: app.MemberRoleID})

	s.Equal([]domain.EffectiveAssignment{projectGrant, inheritedGrant, systemGrant}, byUser)
	s.Equal([]domain.EffectiveAssignment{domainGrant}, byGroup)
	s.Equal([]domain.EffectiveAssignment{projectGrant}, byProject)
	s.Equal([]domain.EffectiveAssignment{domainGrant, inheritedGrant}, byDomain)
	s.Equal([]domain.EffectiveAssignment{inheritedGrant, systemGrant}, byInherited)
	s.Equal([]domain.EffectiveAssignment{domainGrant}, byDirect)
	s.Equal([]domain.EffectiveAssignment{systemGrant}, bySystem)
	s.Equal(byUser, ignoredSystem)
	s.Equal([]domain.EffectiveAssignment{projectGrant}, byRole)
}

func (s *roleAssignmentSuite) TestEffectiveAssignmentsExpandGroupsInheritanceAndImpliedRoles() {
	domainID := s.createDomain("effective-domain")
	project := s.createProject("effective-project", domainID)
	user := s.createUser("effective-user", domainID)
	group := s.createGroup("effective-group", domainID)
	s.Require().NoError(s.service.AddGroupMember(s.admin, group, user))
	s.grant(app.Grant{ProjectID: project, GroupID: group, RoleID: app.MemberRoleID})
	s.grant(app.Grant{DomainID: domainID, UserID: user, RoleID: app.ReaderRoleID, Inherited: true})
	s.grant(app.Grant{System: true, UserID: user, RoleID: app.ReaderRoleID})
	viaGroup := userOn(domain.TargetProject, project, user, app.MemberRoleID)
	viaGroup.Indirect.GroupID = group
	implied := viaGroup
	implied.RoleID, implied.Indirect.RoleID = app.ReaderRoleID, app.MemberRoleID
	viaDomain := userOn(domain.TargetProject, project, user, app.ReaderRoleID)
	viaDomain.Indirect.DomainID = domainID

	effective := s.list(s.admin, app.RoleAssignmentQuery{UserID: user, Effective: true})
	onProject := s.list(s.admin, app.RoleAssignmentQuery{ProjectID: project, Effective: true})
	byRole := s.list(s.admin, app.RoleAssignmentQuery{UserID: user, RoleID: app.ReaderRoleID, Effective: true})

	s.ElementsMatch([]domain.EffectiveAssignment{viaGroup, implied, viaDomain}, effective)
	s.ElementsMatch([]domain.EffectiveAssignment{viaGroup, implied, viaDomain}, onProject)
	s.ElementsMatch([]domain.EffectiveAssignment{implied, viaDomain}, byRole)
}

func (s *roleAssignmentSuite) TestEffectiveListingOfAMissingProjectReadsTheProject() {
	directOnly := false

	_, missing := s.service.ListRoleAssignments(s.admin, app.RoleAssignmentQuery{
		ProjectID: "missing", Effective: true,
	})
	direct, err := s.service.ListRoleAssignments(s.admin, app.RoleAssignmentQuery{
		ProjectID: "missing", Effective: true, Inherited: &directOnly,
	})

	s.EqualError(missing, "Could not find project: missing.")
	s.Require().NoError(err)
	s.Empty(direct)
}

func (s *roleAssignmentSuite) TestInvalidFilterCombinationsAreRefusedAfterPolicy() {
	inheritedOnly := true
	member, err := s.authenticate(s.createUser("plain-member", app.DefaultDomainID), domain.Scope{})
	s.Require().NoError(err)

	for _, test := range []struct {
		query   app.RoleAssignmentQuery
		message string
	}{
		{app.RoleAssignmentQuery{DomainID: "d", ProjectID: "p"}, "Specify a domain or project, not both"},
		{app.RoleAssignmentQuery{DomainID: "d", System: "x"}, "Specify system or domain, not both"},
		{app.RoleAssignmentQuery{ProjectID: "p", System: "all"}, "Specify system or project, not both"},
		{app.RoleAssignmentQuery{UserID: "u", GroupID: "g"}, "Specify a user or group, not both"},
		{app.RoleAssignmentQuery{GroupID: "g", Effective: true},
			"Combining effective and group filter will always result in an empty list."},
		{app.RoleAssignmentQuery{DomainID: "d", Effective: true, Inherited: &inheritedOnly},
			"Combining effective, domain and inherited filters will always result in an empty list."},
	} {
		_, invalid := s.service.ListRoleAssignments(s.admin, test.query)
		_, refused := s.service.ListRoleAssignments(member.ID, test.query)

		s.ErrorIs(invalid, app.ErrValidation, test.message)
		s.EqualError(invalid, test.message)
		s.EqualError(refused, "You are not authorized to perform the requested action: "+
			"identity:list_role_assignments.")
	}
}

func (s *roleAssignmentSuite) TestSubtreeListingUsesTheTreePolicyAndRequiresAProject() {
	domainID := s.createDomain("tree-domain")
	parent := s.createProject("tree-parent", domainID)
	child, err := s.service.CreateProject(s.admin, map[string]any{"project": map[string]any{
		"name": "tree-child", "parent_id": parent, "domain_id": domainID,
	}})
	s.Require().NoError(err)
	user := s.createUser("tree-user", domainID)
	s.grant(app.Grant{ProjectID: child.ID, UserID: user, RoleID: app.MemberRoleID})
	s.grant(app.Grant{ProjectID: parent, UserID: user, RoleID: app.ReaderRoleID, Inherited: true})
	member, err := s.authenticate(user, projectScope(domain.Selector{ID: child.ID}))
	s.Require().NoError(err)

	subtree := s.list(s.admin, app.RoleAssignmentQuery{ProjectID: parent, IncludeSubtree: true})
	effective := s.list(s.admin, app.RoleAssignmentQuery{ProjectID: parent, IncludeSubtree: true, Effective: true})
	_, missing := s.service.ListRoleAssignments(member.ID, app.RoleAssignmentQuery{
		ProjectID: "missing", IncludeSubtree: true,
	})
	_, refused := s.service.ListRoleAssignments(member.ID, app.RoleAssignmentQuery{
		ProjectID: parent, IncludeSubtree: true,
	})
	_, unscoped := s.service.ListRoleAssignments(s.admin, app.RoleAssignmentQuery{IncludeSubtree: true})

	s.Equal([]domain.EffectiveAssignment{
		userOn(domain.TargetProject, child.ID, user, app.MemberRoleID),
		inherited(userOn(domain.TargetProject, parent, user, app.ReaderRoleID)),
	}, subtree)
	viaParent := userOn(domain.TargetProject, child.ID, user, app.ReaderRoleID)
	viaParent.Indirect.ProjectID = parent
	implied := userOn(domain.TargetProject, child.ID, user, app.ReaderRoleID)
	implied.Indirect.RoleID = app.MemberRoleID
	s.ElementsMatch([]domain.EffectiveAssignment{
		userOn(domain.TargetProject, child.ID, user, app.MemberRoleID), implied, viaParent,
	}, effective)
	s.EqualError(missing, "Could not find project: missing.")
	s.EqualError(refused, "You are not authorized to perform the requested action: "+
		"identity:list_role_assignments_for_tree.")
	s.EqualError(unscoped, "scope.project.id must be specified if include_subtree is also specified")
}

func (s *roleAssignmentSuite) TestDomainReadersSeeOnlyTheirDomain() {
	domainID := s.createDomain("reader-domain")
	other := s.createDomain("other-domain")
	project := s.createProject("reader-project", domainID)
	elsewhere := s.createProject("other-project", other)
	reader := s.createUser("domain-reader", domainID)
	s.grant(app.Grant{DomainID: domainID, UserID: reader, RoleID: app.ReaderRoleID})
	s.grant(app.Grant{ProjectID: project, UserID: reader, RoleID: app.MemberRoleID})
	s.grant(app.Grant{ProjectID: elsewhere, UserID: reader, RoleID: app.MemberRoleID})
	s.grant(app.Grant{System: true, UserID: reader, RoleID: app.ReaderRoleID})
	token, err := s.authenticate(reader, domain.Scope{Domain: domain.Selector{ID: domainID}})
	s.Require().NoError(err)

	listed := s.list(token.ID, app.RoleAssignmentQuery{UserID: reader})

	s.Equal([]domain.EffectiveAssignment{
		userOn(domain.TargetDomain, domainID, reader, app.ReaderRoleID),
		userOn(domain.TargetProject, project, reader, app.MemberRoleID),
	}, listed)
}

func (s *roleAssignmentSuite) TestNamesDescribeActorTargetAndRole() {
	domainID := s.createDomain("named-domain")
	project := s.createProject("named-project", domainID)
	user := s.createUser("named-user", domainID)
	group := s.createGroup("named-group", app.DefaultDomainID)
	role := s.createDomainRole("named-role", domainID)
	s.grant(app.Grant{ProjectID: project, UserID: user, RoleID: role})
	s.grant(app.Grant{DomainID: domainID, GroupID: group, RoleID: app.ReaderRoleID})

	byUser, err := s.service.ListRoleAssignments(s.admin, app.RoleAssignmentQuery{UserID: user, IncludeNames: true})
	s.Require().NoError(err)
	byGroup, err := s.service.ListRoleAssignments(s.admin, app.RoleAssignmentQuery{GroupID: group, IncludeNames: true})
	s.Require().NoError(err)

	s.Require().Len(byUser, 1)
	s.Equal(&app.RoleAssignmentNames{
		Actor:  app.NamedReference{Name: "named-user", DomainID: domainID, DomainName: "named-domain"},
		Target: app.NamedReference{Name: "named-project", DomainID: domainID, DomainName: "named-domain"},
		Role:   app.NamedReference{Name: "named-role", DomainID: domainID, DomainName: "named-domain"},
	}, byUser[0].Names)
	s.Require().Len(byGroup, 1)
	s.Equal(&app.RoleAssignmentNames{
		Actor:  app.NamedReference{Name: "named-group", DomainID: app.DefaultDomainID, DomainName: "Default"},
		Target: app.NamedReference{Name: "named-domain"},
		Role:   app.NamedReference{Name: "reader"},
	}, byGroup[0].Names)
}

func (s *roleAssignmentSuite) TestDeletingActorsRemovesEveryAssignment() {
	domainID := s.createDomain("deleted-domain")
	project := s.createProject("deleted-project", domainID)
	user := s.createUser("deleted-user", domainID)
	group := s.createGroup("deleted-group", domainID)
	for _, grant := range []app.Grant{
		{ProjectID: project, RoleID: app.MemberRoleID},
		{DomainID: domainID, RoleID: app.ReaderRoleID},
		{DomainID: domainID, RoleID: app.ReaderRoleID, Inherited: true},
		{System: true, RoleID: app.ReaderRoleID},
	} {
		userGrant, groupGrant := grant, grant
		userGrant.UserID, groupGrant.GroupID = user, group
		s.grant(userGrant)
		s.grant(groupGrant)
	}
	s.Require().Len(s.list(s.admin, app.RoleAssignmentQuery{UserID: user}), 4)
	s.Require().Len(s.list(s.admin, app.RoleAssignmentQuery{GroupID: group}), 4)

	s.Require().NoError(s.service.DeleteUser(s.admin, user))
	s.Require().NoError(s.service.DeleteGroup(s.admin, group))

	s.Empty(s.list(s.admin, app.RoleAssignmentQuery{UserID: user}))
	s.Empty(s.list(s.admin, app.RoleAssignmentQuery{GroupID: group}))
	s.Empty(s.list(s.admin, app.RoleAssignmentQuery{ProjectID: project}))
	s.Empty(s.list(s.admin, app.RoleAssignmentQuery{DomainID: domainID}))
}
