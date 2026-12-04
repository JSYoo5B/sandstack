package identity_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func TestEffectiveListsInheritedProjectAssignmentsOnlyBelowTheirAnchor(t *testing.T) {
	graph := treeGraph()
	graph.Assignments = []domain.Assignment{
		inherited(userOn("u0", "r1", domain.TargetProject, "p1")),
		userOn("u0", "r2", domain.TargetProject, "p2"),
		userOn("u0", "r0", domain.TargetProject, "p0"),
		userOn("u0", "r3", domain.TargetProject, "p4"),
	}

	effective := graph.Effective(domain.AssignmentFilter{ProjectID: "p1", IncludeSubtree: true})

	assert.ElementsMatch(t, []domain.EffectiveAssignment{
		via(userOn("u0", "r1", domain.TargetProject, "p2"), domain.Indirect{ProjectID: "p1"}),
		via(userOn("u0", "r1", domain.TargetProject, "p3"), domain.Indirect{ProjectID: "p1"}),
		via(userOn("u0", "r2", domain.TargetProject, "p2"), domain.Indirect{}),
	}, effective)
}

func TestEffectiveCombinesAncestorUserAndGroupInheritanceWithTheSubtree(t *testing.T) {
	graph := treeGraph()
	graph.Memberships = []domain.Membership{{GroupID: "g0", UserID: "u0"}, {GroupID: "g0", UserID: "u1"}}
	graph.Assignments = []domain.Assignment{
		inherited(userOn("u0", "r0", domain.TargetProject, "p0")),
		inherited(groupOn("g0", "r1", domain.TargetProject, "p0")),
		inherited(userOn("u0", "r2", domain.TargetProject, "p1")),
		userOn("u0", "r3", domain.TargetProject, "p2"),
		userOn("u0", "r2", domain.TargetProject, "p5"),
		userOn("u0", "r3", domain.TargetProject, "p4"),
	}

	effective := graph.Effective(domain.AssignmentFilter{UserID: "u0", ProjectID: "p1", IncludeSubtree: true})

	assert.ElementsMatch(t, []domain.EffectiveAssignment{
		via(userOn("u0", "r0", domain.TargetProject, "p1"), domain.Indirect{ProjectID: "p0"}),
		via(userOn("u0", "r0", domain.TargetProject, "p2"), domain.Indirect{ProjectID: "p0"}),
		via(userOn("u0", "r0", domain.TargetProject, "p3"), domain.Indirect{ProjectID: "p0"}),
		via(userOn("u0", "r1", domain.TargetProject, "p1"), domain.Indirect{ProjectID: "p0", GroupID: "g0"}),
		via(userOn("u0", "r1", domain.TargetProject, "p2"), domain.Indirect{ProjectID: "p0", GroupID: "g0"}),
		via(userOn("u0", "r1", domain.TargetProject, "p3"), domain.Indirect{ProjectID: "p0", GroupID: "g0"}),
		via(userOn("u0", "r2", domain.TargetProject, "p2"), domain.Indirect{ProjectID: "p1"}),
		via(userOn("u0", "r2", domain.TargetProject, "p3"), domain.Indirect{ProjectID: "p1"}),
		via(userOn("u0", "r3", domain.TargetProject, "p2"), domain.Indirect{}),
	}, effective)
}

func TestEffectiveAppliesDomainInheritanceToTheRequestedSubtree(t *testing.T) {
	graph := treeGraph()
	graph.Assignments = []domain.Assignment{
		inherited(userOn("u0", "r1", domain.TargetDomain, "d0")),
		userOn("u0", "r2", domain.TargetProject, "p2"),
		userOn("u0", "r0", domain.TargetProject, "p0"),
		userOn("u0", "r3", domain.TargetProject, "p4"),
	}

	effective := graph.Effective(domain.AssignmentFilter{ProjectID: "p1", IncludeSubtree: true})

	assert.ElementsMatch(t, []domain.EffectiveAssignment{
		via(userOn("u0", "r1", domain.TargetProject, "p1"), domain.Indirect{DomainID: "d0"}),
		via(userOn("u0", "r1", domain.TargetProject, "p2"), domain.Indirect{DomainID: "d0"}),
		via(userOn("u0", "r1", domain.TargetProject, "p3"), domain.Indirect{DomainID: "d0"}),
		via(userOn("u0", "r2", domain.TargetProject, "p2"), domain.Indirect{}),
	}, effective)
}

func TestEffectiveExpandsInheritanceWithoutATargetFilter(t *testing.T) {
	graph := treeGraph()
	graph.Assignments = []domain.Assignment{
		inherited(userOn("u0", "r0", domain.TargetDomain, "d0")),
		inherited(userOn("u0", "r1", domain.TargetProject, "p4")),
		userOn("u0", "r2", domain.TargetDomain, "d0"),
	}

	effective := graph.Effective(domain.AssignmentFilter{UserID: "u0"})

	expected := []domain.EffectiveAssignment{
		via(userOn("u0", "r2", domain.TargetDomain, "d0"), domain.Indirect{}),
		via(userOn("u0", "r1", domain.TargetProject, "p5"), domain.Indirect{ProjectID: "p4"}),
		via(userOn("u0", "r1", domain.TargetProject, "p6"), domain.Indirect{ProjectID: "p4"}),
	}
	for _, project := range []string{"p0", "p1", "p2", "p3", "p4", "p5", "p6"} {
		expected = append(expected,
			via(userOn("u0", "r0", domain.TargetProject, project), domain.Indirect{DomainID: "d0"}))
	}
	assert.ElementsMatch(t, expected, effective)
	assert.Equal(t, []string{"d0"}, graph.DomainIDsForUser("u0"))
	assert.ElementsMatch(t, []string{"p0", "p1", "p2", "p3", "p4", "p5", "p6"}, graph.ProjectIDsForUser("u0"))
}

func TestEffectiveInheritsFromDomainAndAncestorsForASingleProject(t *testing.T) {
	graph := treeGraph()
	graph.Memberships = []domain.Membership{{GroupID: "g0", UserID: "u0"}}
	graph.Assignments = []domain.Assignment{
		inherited(groupOn("g0", "r0", domain.TargetDomain, "d0")),
		inherited(userOn("u0", "r1", domain.TargetProject, "p0")),
		inherited(userOn("u0", "r2", domain.TargetProject, "p2")),
		inherited(userOn("u0", "r3", domain.TargetProject, "p4")),
		userOn("u0", "r3", domain.TargetDomain, "d0"),
	}

	assert.Equal(t, []string{"r1", "r0"}, graph.ProjectRoleIDs("u0", "p2"))
	assert.Equal(t, []string{"r3"}, graph.DomainRoleIDs("u0", "d0"))
	assert.Empty(t, graph.ProjectRoleIDs("u1", "p2"))
	assert.Empty(t, graph.ProjectRoleIDs("u0", "missing"))
}

func TestEffectiveExpandsGroupsToTheirMembersWithoutAUserFilter(t *testing.T) {
	graph := treeGraph()
	graph.Memberships = []domain.Membership{{GroupID: "g0", UserID: "u0"}, {GroupID: "g0", UserID: "u1"}}
	graph.Assignments = []domain.Assignment{groupOn("g0", "r0", domain.TargetProject, "p0")}

	effective := graph.Effective(domain.AssignmentFilter{ProjectID: "p0"})

	assert.Equal(t, []domain.EffectiveAssignment{
		via(userOn("u0", "r0", domain.TargetProject, "p0"), domain.Indirect{GroupID: "g0"}),
		via(userOn("u1", "r0", domain.TargetProject, "p0"), domain.Indirect{GroupID: "g0"}),
	}, effective)
}

func TestEffectiveKeepsGroupsWhenSourcedFromGroups(t *testing.T) {
	graph := treeGraph()
	graph.Projects = append(graph.Projects, domain.ProjectNode{ID: "d1", IsDomain: true})
	graph.Memberships = []domain.Membership{
		{GroupID: "g0", UserID: "u0"}, {GroupID: "g0", UserID: "u1"}, {GroupID: "g1", UserID: "u0"},
	}
	graph.Assignments = []domain.Assignment{
		userOn("u0", "r0", domain.TargetDomain, "d0"),
		groupOn("g0", "r1", domain.TargetDomain, "d1"),
		inherited(groupOn("g1", "r2", domain.TargetDomain, "d0")),
		groupOn("g1", "r2", domain.TargetProject, "p1"),
		inherited(userOn("u2", "r1", domain.TargetProject, "p1")),
		groupOn("g2", "r2", domain.TargetProject, "p2"),
	}
	filter := domain.AssignmentFilter{SourceGroupIDs: []string{"g0", "g1"}}

	effective := graph.Effective(filter)

	expected := []domain.EffectiveAssignment{
		via(groupOn("g0", "r1", domain.TargetDomain, "d1"), domain.Indirect{}),
		via(groupOn("g1", "r2", domain.TargetProject, "p1"), domain.Indirect{}),
	}
	for _, project := range []string{"p0", "p1", "p2", "p3", "p4", "p5", "p6"} {
		expected = append(expected,
			via(groupOn("g1", "r2", domain.TargetProject, project), domain.Indirect{DomainID: "d0"}))
	}
	assert.ElementsMatch(t, expected, effective)

	filter.RoleID = "r1"
	assert.Equal(t, []domain.EffectiveAssignment{
		via(groupOn("g0", "r1", domain.TargetDomain, "d1"), domain.Indirect{}),
	}, graph.Effective(filter))
}

func TestEffectiveExpandsImpliedRoleTrees(t *testing.T) {
	graph := treeGraph()
	graph.Implications = []domain.ImpliedRole{
		{PriorRoleID: "r0", ImpliedRoleID: "r1"},
		{PriorRoleID: "r1", ImpliedRoleID: "r2"},
		{PriorRoleID: "r1", ImpliedRoleID: "r3"},
	}
	graph.Assignments = []domain.Assignment{userOn("u0", "r0", domain.TargetDomain, "d0")}

	effective := graph.Effective(domain.AssignmentFilter{UserID: "u0"})

	assert.ElementsMatch(t, []domain.EffectiveAssignment{
		via(userOn("u0", "r0", domain.TargetDomain, "d0"), domain.Indirect{}),
		via(userOn("u0", "r1", domain.TargetDomain, "d0"), domain.Indirect{RoleID: "r0"}),
		via(userOn("u0", "r2", domain.TargetDomain, "d0"), domain.Indirect{RoleID: "r1"}),
		via(userOn("u0", "r3", domain.TargetDomain, "d0"), domain.Indirect{RoleID: "r1"}),
	}, effective)
	assert.Equal(t, []domain.Assignment{userOn("u0", "r0", domain.TargetDomain, "d0")},
		graph.Direct(domain.AssignmentFilter{UserID: "u0"}))
}

func TestEffectiveStopsAtCircularInferences(t *testing.T) {
	graph := treeGraph()
	graph.Implications = []domain.ImpliedRole{
		{PriorRoleID: "r0", ImpliedRoleID: "r1"},
		{PriorRoleID: "r1", ImpliedRoleID: "r2"},
		{PriorRoleID: "r1", ImpliedRoleID: "r3"},
		{PriorRoleID: "r3", ImpliedRoleID: "r0"},
	}
	graph.Assignments = []domain.Assignment{userOn("u0", "r0", domain.TargetProject, "p0")}

	effective := graph.Effective(domain.AssignmentFilter{UserID: "u0"})

	assert.ElementsMatch(t, []domain.EffectiveAssignment{
		via(userOn("u0", "r0", domain.TargetProject, "p0"), domain.Indirect{}),
		via(userOn("u0", "r0", domain.TargetProject, "p0"), domain.Indirect{RoleID: "r3"}),
		via(userOn("u0", "r1", domain.TargetProject, "p0"), domain.Indirect{RoleID: "r0"}),
		via(userOn("u0", "r2", domain.TargetProject, "p0"), domain.Indirect{RoleID: "r1"}),
		via(userOn("u0", "r3", domain.TargetProject, "p0"), domain.Indirect{RoleID: "r1"}),
	}, effective)
}

func TestEffectiveKeepsEveryPriorOfADirectedImplicationGraph(t *testing.T) {
	graph := treeGraph()
	graph.Roles = append(graph.Roles, domain.RoleNode{ID: "r4"}, domain.RoleNode{ID: "r5"})
	graph.Implications = []domain.ImpliedRole{
		{PriorRoleID: "r0", ImpliedRoleID: "r1"},
		{PriorRoleID: "r0", ImpliedRoleID: "r2"},
		{PriorRoleID: "r1", ImpliedRoleID: "r3"},
		{PriorRoleID: "r1", ImpliedRoleID: "r4"},
		{PriorRoleID: "r5", ImpliedRoleID: "r4"},
	}
	graph.Assignments = []domain.Assignment{
		userOn("u0", "r0", domain.TargetProject, "p0"),
		userOn("u0", "r5", domain.TargetProject, "p0"),
	}

	effective := graph.Effective(domain.AssignmentFilter{UserID: "u0"})

	assert.ElementsMatch(t, []domain.EffectiveAssignment{
		via(userOn("u0", "r0", domain.TargetProject, "p0"), domain.Indirect{}),
		via(userOn("u0", "r5", domain.TargetProject, "p0"), domain.Indirect{}),
		via(userOn("u0", "r1", domain.TargetProject, "p0"), domain.Indirect{RoleID: "r0"}),
		via(userOn("u0", "r2", domain.TargetProject, "p0"), domain.Indirect{RoleID: "r0"}),
		via(userOn("u0", "r3", domain.TargetProject, "p0"), domain.Indirect{RoleID: "r1"}),
		via(userOn("u0", "r4", domain.TargetProject, "p0"), domain.Indirect{RoleID: "r1"}),
		via(userOn("u0", "r4", domain.TargetProject, "p0"), domain.Indirect{RoleID: "r5"}),
	}, effective)
	assert.ElementsMatch(t, []string{"r0", "r1", "r2", "r3", "r4", "r5"}, graph.ProjectRoleIDs("u0", "p0"))
}

func TestEffectiveFiltersByRoleAfterImplication(t *testing.T) {
	graph := treeGraph()
	graph.Implications = []domain.ImpliedRole{
		{PriorRoleID: "r0", ImpliedRoleID: "r1"},
		{PriorRoleID: "r1", ImpliedRoleID: "r2"},
		{PriorRoleID: "r1", ImpliedRoleID: "r3"},
	}
	graph.Assignments = []domain.Assignment{
		userOn("u0", "r0", domain.TargetProject, "p0"),
		userOn("u0", "r3", domain.TargetProject, "p1"),
	}

	effective := graph.Effective(domain.AssignmentFilter{RoleID: "r3"})

	assert.ElementsMatch(t, []domain.EffectiveAssignment{
		via(userOn("u0", "r3", domain.TargetProject, "p0"), domain.Indirect{RoleID: "r1"}),
		via(userOn("u0", "r3", domain.TargetProject, "p1"), domain.Indirect{}),
	}, effective)
}

func TestEffectiveImpliesRolesOfInheritedAssignments(t *testing.T) {
	graph := treeGraph()
	graph.Projects = graph.Projects[:2]
	graph.Implications = []domain.ImpliedRole{{PriorRoleID: "r0", ImpliedRoleID: "r1"}}
	graph.Assignments = []domain.Assignment{inherited(userOn("u0", "r0", domain.TargetDomain, "d0"))}

	effective := graph.Effective(domain.AssignmentFilter{UserID: "u0"})

	assert.ElementsMatch(t, []domain.EffectiveAssignment{
		via(userOn("u0", "r0", domain.TargetProject, "p0"), domain.Indirect{DomainID: "d0"}),
		via(userOn("u0", "r1", domain.TargetProject, "p0"), domain.Indirect{DomainID: "d0", RoleID: "r0"}),
	}, effective)
}

func TestEffectiveStripsDomainSpecificRolesAfterImplication(t *testing.T) {
	graph := treeGraph()
	graph.Roles = append(graph.Roles, domain.RoleNode{ID: "dr0", DomainID: "d0"}, domain.RoleNode{ID: "dr1", DomainID: "d0"})
	graph.Implications = []domain.ImpliedRole{
		{PriorRoleID: "dr0", ImpliedRoleID: "dr1"},
		{PriorRoleID: "dr1", ImpliedRoleID: "r0"},
		{PriorRoleID: "dr1", ImpliedRoleID: "r1"},
	}
	graph.Assignments = []domain.Assignment{userOn("u0", "dr0", domain.TargetProject, "p0")}

	stripped := graph.Effective(domain.AssignmentFilter{UserID: "u0"})
	kept := graph.Effective(domain.AssignmentFilter{UserID: "u0", KeepDomainRoles: true})

	assert.ElementsMatch(t, []domain.EffectiveAssignment{
		via(userOn("u0", "r0", domain.TargetProject, "p0"), domain.Indirect{RoleID: "dr1"}),
		via(userOn("u0", "r1", domain.TargetProject, "p0"), domain.Indirect{RoleID: "dr1"}),
	}, stripped)
	assert.Len(t, kept, 4)
	assert.Equal(t, []domain.Assignment{userOn("u0", "dr0", domain.TargetProject, "p0")},
		graph.Direct(domain.AssignmentFilter{UserID: "u0"}))
}

func TestEffectiveReturnsNothingForGroupOrInheritedDomainFilters(t *testing.T) {
	graph := treeGraph()
	graph.Memberships = []domain.Membership{{GroupID: "g0", UserID: "u0"}}
	graph.Assignments = []domain.Assignment{
		groupOn("g0", "r0", domain.TargetDomain, "d0"),
		inherited(userOn("u0", "r1", domain.TargetDomain, "d0")),
	}
	inheritedOnly := true

	assert.Empty(t, graph.Effective(domain.AssignmentFilter{GroupID: "g0"}))
	assert.Empty(t, graph.Effective(domain.AssignmentFilter{DomainID: "d0", Inherited: &inheritedOnly}))
	assert.Equal(t, []domain.EffectiveAssignment{
		via(userOn("u0", "r0", domain.TargetDomain, "d0"), domain.Indirect{GroupID: "g0"}),
	}, graph.Effective(domain.AssignmentFilter{DomainID: "d0"}))
}

func TestEffectiveExcludesSystemAssignments(t *testing.T) {
	graph := treeGraph()
	graph.Assignments = []domain.Assignment{userOn("u0", "r0", domain.TargetSystem, domain.SystemAll)}

	assert.Empty(t, graph.Effective(domain.AssignmentFilter{UserID: "u0"}))
	assert.Empty(t, graph.ProjectIDsForUser("u0"))
}

func TestSystemRoleIDsCombineGroupAndUserGrantsWithImplications(t *testing.T) {
	graph := treeGraph()
	graph.Memberships = []domain.Membership{{GroupID: "g0", UserID: "u0"}}
	graph.Implications = []domain.ImpliedRole{{PriorRoleID: "r1", ImpliedRoleID: "r2"}}
	graph.Assignments = []domain.Assignment{
		userOn("u0", "r0", domain.TargetSystem, domain.SystemAll),
		groupOn("g0", "r1", domain.TargetSystem, domain.SystemAll),
		groupOn("g0", "r0", domain.TargetSystem, domain.SystemAll),
		userOn("u1", "r3", domain.TargetSystem, domain.SystemAll),
		userOn("u0", "r3", domain.TargetProject, "p0"),
	}

	assert.Equal(t, []string{"r1", "r0", "r2"}, graph.SystemRoleIDs("u0"))
	assert.Equal(t, []string{"r3"}, graph.SystemRoleIDs("u1"))
	assert.Empty(t, graph.SystemRoleIDs("u2"))
}

func TestDirectListsSystemAssignmentsUnlessATargetIsRequested(t *testing.T) {
	graph := treeGraph()
	system := userOn("u0", "r0", domain.TargetSystem, domain.SystemAll)
	groupSystem := groupOn("g0", "r1", domain.TargetSystem, domain.SystemAll)
	project := userOn("u0", "r1", domain.TargetProject, "p0")
	inheritedDomain := inherited(groupOn("g0", "r2", domain.TargetDomain, "d0"))
	graph.Assignments = []domain.Assignment{system, project, groupSystem, inheritedDomain}
	inheritedOnly := true

	assert.Equal(t, []domain.Assignment{project, inheritedDomain, system, groupSystem},
		graph.Direct(domain.AssignmentFilter{}))
	assert.Equal(t, []domain.Assignment{project, system}, graph.Direct(domain.AssignmentFilter{UserID: "u0"}))
	assert.Equal(t, []domain.Assignment{system, groupSystem}, graph.Direct(domain.AssignmentFilter{System: true}))
	assert.Equal(t, []domain.Assignment{groupSystem}, graph.Direct(domain.AssignmentFilter{System: true, GroupID: "g0"}))
	assert.Equal(t, []domain.Assignment{project}, graph.Direct(domain.AssignmentFilter{ProjectID: "p0"}))
	assert.Equal(t, []domain.Assignment{inheritedDomain, system, groupSystem},
		graph.Direct(domain.AssignmentFilter{Inherited: &inheritedOnly}))
	assert.Equal(t, []domain.Assignment{inheritedDomain}, graph.Direct(domain.AssignmentFilter{DomainID: "d0"}))
}

func TestDirectIncludesTheSubtreeWhenRequested(t *testing.T) {
	graph := treeGraph()
	graph.Assignments = []domain.Assignment{
		userOn("u0", "r0", domain.TargetProject, "p0"),
		userOn("u0", "r1", domain.TargetProject, "p2"),
		userOn("u0", "r2", domain.TargetProject, "p1"),
		userOn("u0", "r3", domain.TargetProject, "p4"),
	}

	assert.Equal(t, []domain.Assignment{graph.Assignments[1], graph.Assignments[2]},
		graph.Direct(domain.AssignmentFilter{ProjectID: "p1", IncludeSubtree: true}))
}

func treeGraph() domain.AssignmentGraph {
	return domain.AssignmentGraph{
		Projects: []domain.ProjectNode{
			{ID: "d0", IsDomain: true},
			{ID: "p0", DomainID: "d0", ParentID: "d0"},
			{ID: "p1", DomainID: "d0", ParentID: "p0"},
			{ID: "p2", DomainID: "d0", ParentID: "p1"},
			{ID: "p3", DomainID: "d0", ParentID: "p1"},
			{ID: "p4", DomainID: "d0", ParentID: "p0"},
			{ID: "p5", DomainID: "d0", ParentID: "p4"},
			{ID: "p6", DomainID: "d0", ParentID: "p4"},
		},
		Roles: []domain.RoleNode{{ID: "r0"}, {ID: "r1"}, {ID: "r2"}, {ID: "r3"}},
	}
}

func userOn(userID, roleID string, target domain.TargetKind, targetID string) domain.Assignment {
	return domain.Assignment{
		RoleID: roleID, ActorKind: domain.ActorUser, ActorID: userID, TargetKind: target, TargetID: targetID,
	}
}

func groupOn(groupID, roleID string, target domain.TargetKind, targetID string) domain.Assignment {
	return domain.Assignment{
		RoleID: roleID, ActorKind: domain.ActorGroup, ActorID: groupID, TargetKind: target, TargetID: targetID,
	}
}

func inherited(assignment domain.Assignment) domain.Assignment {
	assignment.Inherited = true
	return assignment
}

func via(assignment domain.Assignment, indirect domain.Indirect) domain.EffectiveAssignment {
	return domain.EffectiveAssignment{Assignment: assignment, Indirect: indirect}
}
