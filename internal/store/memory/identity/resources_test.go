package identity

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

func TestDomainsAreProjectsActingAsDomains(t *testing.T) {
	store := NewResources()
	require.True(t, store.CreateDomain(domain.DomainRecord{ID: "d0", Name: "default", Enabled: true}))
	require.True(t, store.CreateDomain(domain.DomainRecord{ID: "d1", Name: "tenants", Enabled: true}))
	require.True(t, store.CreateProject(projectIn("d0", "p0", "d0")))

	project, found := store.GetProject("d0")
	require.True(t, found)
	assert.True(t, project.IsDomain)
	assert.Equal(t, []string{"d0", "d1"}, domainIDs(store.ListDomains()))
	assert.Equal(t, []string{"d0", "d1", "p0"}, projectIDs(store.ListProjects()))

	_, found = store.GetDomain("p0")
	assert.False(t, found)
	tenants, found := store.FindDomain("tenants")
	require.True(t, found)
	assert.Equal(t, "d1", tenants.ID)
	_, found = store.FindProject("", "tenants")
	assert.False(t, found)
	assert.False(t, store.CreateDomain(domain.DomainRecord{ID: "d2", Name: "tenants"}))
	assert.False(t, store.CreateProject(projectIn("d1", "p0", "d1")))
	assert.False(t, store.UpdateDomain(domain.DomainRecord{ID: "p0", Name: "renamed"}))

	require.True(t, store.UpdateDomain(domain.DomainRecord{ID: "d1", Name: "renamed"}))
	updated, found := store.GetDomain("d1")
	require.True(t, found)
	assert.Equal(t, "renamed", updated.Name)
	assert.False(t, updated.Enabled)
}

func TestProjectsEnforceNameUniquenessPerDomain(t *testing.T) {
	store := NewResources()
	require.True(t, store.CreateDomain(domain.DomainRecord{ID: "d0", Name: "default"}))
	require.True(t, store.CreateDomain(domain.DomainRecord{ID: "d1", Name: "other"}))
	require.True(t, store.CreateProject(projectIn("d0", "p0", "d0")))
	require.True(t, store.CreateProject(domain.ProjectRecord{ID: "p1", Name: "p1", DomainID: "d0", ParentID: "d0"}))

	assert.False(t, store.CreateProject(domain.ProjectRecord{ID: "p2", Name: "p0", DomainID: "d0", ParentID: "d0"}))
	assert.True(t, store.CreateProject(domain.ProjectRecord{ID: "p2", Name: "p0", DomainID: "d1", ParentID: "d1"}))
	assert.False(t, store.UpdateProject(domain.ProjectRecord{ID: "p1", Name: "p0", DomainID: "d0", ParentID: "d0"}))
	assert.False(t, store.UpdateProject(domain.ProjectRecord{ID: "missing", Name: "x", DomainID: "d0"}))

	found, ok := store.FindProject("d1", "p0")
	require.True(t, ok)
	assert.Equal(t, "p2", found.ID)
}

func TestProjectHierarchyListsParentsAndSubtree(t *testing.T) {
	store := hierarchyStore(t)

	assert.Equal(t, []string{"p1", "p0", "d0"}, projectIDs(store.ListProjectParents("p2")))
	assert.Equal(t, []string{"p1", "p4", "p2", "p3", "p5"}, projectIDs(store.ListProjectSubtree("p0")))
	assert.Empty(t, store.ListProjectSubtree("p5"))
	assert.Empty(t, store.ListProjectParents("d0"))
	assert.Empty(t, store.ListProjectParents("missing"))
}

func TestDeleteProjectRequiresALeafAndRemovesItsGrants(t *testing.T) {
	store := hierarchyStore(t)
	require.True(t, store.CreateUser(domain.UserRecord{ID: "u0", Name: "u0", DomainID: "d0", DefaultProjectID: "p5"}))
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "r0", Name: "member"}))
	kept := userGrant("u0", "r0", domain.TargetProject, "p4")
	require.True(t, store.AddAssignment(userGrant("u0", "r0", domain.TargetProject, "p5")))
	require.True(t, store.AddAssignment(kept))

	assert.False(t, store.DeleteProject("p4"))
	assert.True(t, store.DeleteProject("p5"))
	assert.False(t, store.DeleteProject("p5"))

	user, found := store.GetUser("u0")
	require.True(t, found)
	assert.Empty(t, user.DefaultProjectID)
	assert.Equal(t, []domain.Assignment{kept}, store.AssignmentGraph().Assignments)
	assert.True(t, store.DeleteProject("p4"))
}

func TestDeleteDomainRemovesItsContentsAndKeepsOtherDomains(t *testing.T) {
	store := hierarchyStore(t)
	require.True(t, store.CreateDomain(domain.DomainRecord{ID: "d1", Name: "other"}))
	require.True(t, store.CreateProject(projectIn("d1", "q0", "d1")))
	require.True(t, store.CreateUser(domain.UserRecord{ID: "u0", Name: "u0", DomainID: "d0"}))
	require.True(t, store.CreateUser(domain.UserRecord{ID: "u1", Name: "u1", DomainID: "d1", DefaultProjectID: "p2"}))
	require.True(t, store.CreateGroup(domain.GroupRecord{ID: "g0", Name: "g0", DomainID: "d0"}))
	require.True(t, store.CreateGroup(domain.GroupRecord{ID: "g1", Name: "g1", DomainID: "d1"}))
	require.True(t, store.AddGroupMember("g0", "u1"))
	require.True(t, store.AddGroupMember("g1", "u0"))
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "r0", Name: "member"}))
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "dr0", Name: "auditor", DomainID: "d0"}))
	system := userGrant("u0", "r0", domain.TargetSystem, domain.SystemAll)
	kept := userGrant("u1", "r0", domain.TargetProject, "q0")
	for _, assignment := range []domain.Assignment{
		userGrant("u1", "r0", domain.TargetDomain, "d0"),
		userGrant("u1", "r0", domain.TargetProject, "p3"),
		userGrant("u0", "r0", domain.TargetProject, "q0"),
		system,
		kept,
	} {
		require.True(t, store.AddAssignment(assignment))
	}

	require.True(t, store.DeleteDomain("d0"))

	assert.Equal(t, []string{"d1", "q0"}, projectIDs(store.ListProjects()))
	assert.Equal(t, []string{"u1"}, userIDs(store.ListUsers()))
	assert.Equal(t, []string{"g1"}, groupIDs(store.ListGroups()))
	assert.Empty(t, store.AssignmentGraph().Memberships)
	assert.Equal(t, []domain.Assignment{system, kept}, store.AssignmentGraph().Assignments)
	assert.Len(t, store.ListRoles(), 2)
	user, found := store.GetUser("u1")
	require.True(t, found)
	assert.Empty(t, user.DefaultProjectID)
	assert.False(t, store.DeleteDomain("d0"))
}

func TestDeleteProjectOfADomainDeletesTheDomain(t *testing.T) {
	store := hierarchyStore(t)

	assert.False(t, store.DeleteDomain("p0"))
	assert.True(t, store.DeleteProject("d0"))
	assert.Empty(t, store.ListProjects())
}

func TestDeleteUserRemovesMembershipsAndGrantsButNotSystemGrants(t *testing.T) {
	store := hierarchyStore(t)
	require.True(t, store.CreateUser(domain.UserRecord{ID: "same", Name: "user", DomainID: "d0"}))
	require.True(t, store.CreateGroup(domain.GroupRecord{ID: "same", Name: "group", DomainID: "d0"}))
	require.True(t, store.AddGroupMember("same", "same"))
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "r0", Name: "member"}))
	system := userGrant("same", "r0", domain.TargetSystem, domain.SystemAll)
	sharedIDGrant := groupGrant("same", "r0", domain.TargetProject, "p0")
	for _, assignment := range []domain.Assignment{
		userGrant("same", "r0", domain.TargetProject, "p0"),
		userGrant("same", "r0", domain.TargetDomain, "d0"),
		system,
		sharedIDGrant,
	} {
		require.True(t, store.AddAssignment(assignment))
	}

	assert.True(t, store.DeleteUser("same"))
	assert.False(t, store.DeleteUser("same"))

	assert.Empty(t, store.ListGroupMembers("same"))
	assert.Equal(t, []domain.Assignment{system, sharedIDGrant}, store.AssignmentGraph().Assignments)
}

func TestDeleteGroupRemovesMembershipsAndGrantsButNotSystemGrants(t *testing.T) {
	store := hierarchyStore(t)
	require.True(t, store.CreateUser(domain.UserRecord{ID: "u0", Name: "u0", DomainID: "d0"}))
	require.True(t, store.CreateGroup(domain.GroupRecord{ID: "g0", Name: "g0", DomainID: "d0"}))
	require.True(t, store.AddGroupMember("g0", "u0"))
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "r0", Name: "member"}))
	system := groupGrant("g0", "r0", domain.TargetSystem, domain.SystemAll)
	memberGrant := userGrant("u0", "r0", domain.TargetProject, "p0")
	require.True(t, store.AddAssignment(groupGrant("g0", "r0", domain.TargetProject, "p0")))
	require.True(t, store.AddAssignment(system))
	require.True(t, store.AddAssignment(memberGrant))

	assert.True(t, store.DeleteGroup("g0"))

	assert.Empty(t, store.ListUserGroups("u0"))
	assert.Equal(t, []domain.Assignment{system, memberGrant}, store.AssignmentGraph().Assignments)
}

func TestUsersAndGroupsAreUniquePerDomain(t *testing.T) {
	store := NewResources()
	require.True(t, store.CreateUser(domain.UserRecord{ID: "u0", Name: "alice", DomainID: "d0"}))
	require.True(t, store.CreateUser(domain.UserRecord{ID: "u1", Name: "bob", DomainID: "d0"}))
	require.True(t, store.CreateGroup(domain.GroupRecord{ID: "g0", Name: "admins", DomainID: "d0"}))

	assert.False(t, store.CreateUser(domain.UserRecord{ID: "u0", Name: "carol", DomainID: "d0"}))
	assert.False(t, store.CreateUser(domain.UserRecord{ID: "u2", Name: "alice", DomainID: "d0"}))
	assert.True(t, store.CreateUser(domain.UserRecord{ID: "u2", Name: "alice", DomainID: "d1"}))
	assert.False(t, store.UpdateUser(domain.UserRecord{ID: "u1", Name: "alice", DomainID: "d0"}))
	assert.True(t, store.UpdateUser(domain.UserRecord{ID: "u1", Name: "bobby", DomainID: "d0", Enabled: true}))
	assert.False(t, store.CreateGroup(domain.GroupRecord{ID: "g1", Name: "admins", DomainID: "d0"}))
	assert.True(t, store.CreateGroup(domain.GroupRecord{ID: "g1", Name: "admins", DomainID: "d1"}))
	assert.False(t, store.UpdateGroup(domain.GroupRecord{ID: "g1", Name: "admins", DomainID: "d0"}))

	assert.Equal(t, []string{"u0", "u1", "u2"}, userIDs(store.ListUsers()))
	user, found := store.FindUser("d0", "bobby")
	require.True(t, found)
	assert.True(t, user.Enabled)
	group, found := store.FindGroup("d1", "admins")
	require.True(t, found)
	assert.Equal(t, "g1", group.ID)
}

func TestGroupMembershipIsIdempotentAndRequiresBothEnds(t *testing.T) {
	store := NewResources()
	require.True(t, store.CreateUser(domain.UserRecord{ID: "u0", Name: "u0", DomainID: "d0"}))
	require.True(t, store.CreateUser(domain.UserRecord{ID: "u1", Name: "u1", DomainID: "d0"}))
	require.True(t, store.CreateGroup(domain.GroupRecord{ID: "g0", Name: "g0", DomainID: "d0"}))
	require.True(t, store.CreateGroup(domain.GroupRecord{ID: "g1", Name: "g1", DomainID: "d0"}))

	assert.True(t, store.AddGroupMember("g0", "u1"))
	assert.True(t, store.AddGroupMember("g0", "u0"))
	assert.True(t, store.AddGroupMember("g1", "u0"))
	assert.False(t, store.AddGroupMember("g0", "u0"))
	assert.False(t, store.AddGroupMember("g0", "missing"))
	assert.False(t, store.AddGroupMember("missing", "u0"))

	assert.True(t, store.IsGroupMember("g0", "u0"))
	assert.Equal(t, []string{"u1", "u0"}, userIDs(store.ListGroupMembers("g0")))
	assert.Equal(t, []string{"g0", "g1"}, groupIDs(store.ListUserGroups("u0")))

	assert.True(t, store.RemoveGroupMember("g0", "u0"))
	assert.False(t, store.RemoveGroupMember("g0", "u0"))
	assert.False(t, store.IsGroupMember("g0", "u0"))
}

func TestRolesAreUniquePerDomainAndDeleteCascades(t *testing.T) {
	store := NewResources()
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "r0", Name: "admin"}))
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "r1", Name: "member"}))
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "r2", Name: "reader"}))
	assert.False(t, store.CreateRole(domain.RoleRecord{ID: "r3", Name: "admin"}))
	assert.True(t, store.CreateRole(domain.RoleRecord{ID: "r3", Name: "admin", DomainID: "d0"}))
	assert.False(t, store.UpdateRole(domain.RoleRecord{ID: "r3", Name: "admin"}))
	require.True(t, store.CreateImpliedRole(domain.ImpliedRole{PriorRoleID: "r0", ImpliedRoleID: "r1"}))
	require.True(t, store.CreateImpliedRole(domain.ImpliedRole{PriorRoleID: "r1", ImpliedRoleID: "r2"}))
	require.True(t, store.CreateImpliedRole(domain.ImpliedRole{PriorRoleID: "r3", ImpliedRoleID: "r2"}))
	kept := userGrant("u0", "r2", domain.TargetProject, "p0")
	require.True(t, store.AddAssignment(userGrant("u0", "r1", domain.TargetProject, "p0")))
	require.True(t, store.AddAssignment(userGrant("u0", "r1", domain.TargetSystem, domain.SystemAll)))
	require.True(t, store.AddAssignment(kept))

	require.True(t, store.DeleteRole("r1"))

	assert.False(t, store.DeleteRole("r1"))
	assert.Equal(t, []domain.ImpliedRole{{PriorRoleID: "r3", ImpliedRoleID: "r2"}}, store.ListRoleInferences())
	assert.Equal(t, []domain.Assignment{kept}, store.AssignmentGraph().Assignments)
	role, found := store.FindRole("d0", "admin")
	require.True(t, found)
	assert.Equal(t, "r3", role.ID)
}

func TestImpliedRolesRequireExistingRolesAndAreUnique(t *testing.T) {
	store := NewResources()
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "r0", Name: "admin"}))
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "r1", Name: "member"}))
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "r2", Name: "reader"}))
	implication := domain.ImpliedRole{PriorRoleID: "r0", ImpliedRoleID: "r1"}

	assert.True(t, store.CreateImpliedRole(implication))
	assert.True(t, store.CreateImpliedRole(domain.ImpliedRole{PriorRoleID: "r0", ImpliedRoleID: "r2"}))
	assert.True(t, store.CreateImpliedRole(domain.ImpliedRole{PriorRoleID: "r1", ImpliedRoleID: "r2"}))
	assert.False(t, store.CreateImpliedRole(implication))
	assert.False(t, store.CreateImpliedRole(domain.ImpliedRole{PriorRoleID: "missing", ImpliedRoleID: "r1"}))
	assert.False(t, store.CreateImpliedRole(domain.ImpliedRole{PriorRoleID: "r0", ImpliedRoleID: "missing"}))

	assert.True(t, store.HasImpliedRole(implication))
	assert.Equal(t, []domain.ImpliedRole{implication, {PriorRoleID: "r0", ImpliedRoleID: "r2"}},
		store.ListImpliedRoles("r0"))
	assert.True(t, store.DeleteImpliedRole(implication))
	assert.False(t, store.DeleteImpliedRole(implication))
	assert.False(t, store.HasImpliedRole(implication))
}

func TestAssignmentsAreSetsInCreationOrder(t *testing.T) {
	store := NewResources()
	first := userGrant("u0", "r0", domain.TargetProject, "p0")
	inherited := first
	inherited.Inherited = true
	second := groupGrant("u0", "r0", domain.TargetProject, "p0")

	assert.True(t, store.AddAssignment(first))
	assert.True(t, store.AddAssignment(inherited))
	assert.True(t, store.AddAssignment(second))
	assert.False(t, store.AddAssignment(first))
	assert.True(t, store.HasAssignment(inherited))
	assert.Equal(t, []domain.Assignment{first, inherited, second}, store.AssignmentGraph().Assignments)

	assert.True(t, store.RemoveAssignment(inherited))
	assert.False(t, store.RemoveAssignment(inherited))
	assert.True(t, store.HasAssignment(first))
	assert.False(t, store.HasAssignment(inherited))
}

func TestAssignmentGraphComputesEffectiveRolesFromStoredState(t *testing.T) {
	store := hierarchyStore(t)
	require.True(t, store.CreateUser(domain.UserRecord{ID: "u0", Name: "u0", DomainID: "d0"}))
	require.True(t, store.CreateGroup(domain.GroupRecord{ID: "g0", Name: "g0", DomainID: "d0"}))
	require.True(t, store.AddGroupMember("g0", "u0"))
	for _, role := range []domain.RoleRecord{
		{ID: "admin", Name: "admin"}, {ID: "member", Name: "member"}, {ID: "reader", Name: "reader"},
	} {
		require.True(t, store.CreateRole(role))
	}
	require.True(t, store.CreateImpliedRole(domain.ImpliedRole{PriorRoleID: "member", ImpliedRoleID: "reader"}))
	inheritedAdmin := userGrant("u0", "admin", domain.TargetProject, "p1")
	inheritedAdmin.Inherited = true
	require.True(t, store.AddAssignment(groupGrant("g0", "member", domain.TargetProject, "p2")))
	require.True(t, store.AddAssignment(inheritedAdmin))

	graph := store.AssignmentGraph()
	require.True(t, store.DeleteGroup("g0"))

	assert.Equal(t, []string{"admin", "member", "reader"}, graph.ProjectRoleIDs("u0", "p2"))
	assert.Equal(t, []string{"admin"}, store.AssignmentGraph().ProjectRoleIDs("u0", "p2"))
	assert.Empty(t, store.AssignmentGraph().ProjectRoleIDs("u0", "p1"))
}

func TestRecordsDoNotShareMutableStateWithCallers(t *testing.T) {
	store := NewResources()
	description := "original"
	project := domain.ProjectRecord{
		ID: "p0", Name: "p0", DomainID: "d0", Description: &description,
		Tags: []string{"a"}, Extra: domain.Attributes{"k": "v"},
	}
	require.True(t, store.CreateProject(project))
	user := domain.UserRecord{ID: "u0", Name: "u0", DomainID: "d0", Passwords: []domain.Password{{Hash: []byte{1}}}}
	require.True(t, store.CreateUser(user))

	*project.Description = "changed"
	project.Tags[0] = "b"
	user.Passwords[0].Hash[0] = 2
	listed := store.ListProjects()
	listed[0].Extra["k"] = "changed"

	stored, found := store.GetProject("p0")
	require.True(t, found)
	assert.Equal(t, "original", *stored.Description)
	assert.Equal(t, []string{"a"}, stored.Tags)
	assert.Equal(t, "v", stored.Extra["k"])
	storedUser, found := store.GetUser("u0")
	require.True(t, found)
	assert.Equal(t, []byte{1}, storedUser.Passwords[0].Hash)
}

func TestClearRemovesEveryResource(t *testing.T) {
	store := hierarchyStore(t)
	require.True(t, store.CreateUser(domain.UserRecord{ID: "u0", Name: "u0", DomainID: "d0"}))
	require.True(t, store.CreateRole(domain.RoleRecord{ID: "r0", Name: "member"}))
	require.True(t, store.AddAssignment(userGrant("u0", "r0", domain.TargetProject, "p0")))

	store.Clear()

	assert.Empty(t, store.ListProjects())
	assert.Empty(t, store.ListUsers())
	assert.Empty(t, store.ListRoles())
	assert.Equal(t, domain.AssignmentGraph{
		Projects: []domain.ProjectNode{}, Roles: []domain.RoleNode{},
	}, store.AssignmentGraph())
}

func hierarchyStore(t *testing.T) *Resources {
	t.Helper()
	store := NewResources()
	require.True(t, store.CreateDomain(domain.DomainRecord{ID: "d0", Name: "default", Enabled: true}))
	for _, project := range []domain.ProjectRecord{
		projectIn("d0", "p0", "d0"),
		projectIn("d0", "p1", "p0"),
		projectIn("d0", "p2", "p1"),
		projectIn("d0", "p4", "p0"),
		projectIn("d0", "p3", "p1"),
		projectIn("d0", "p5", "p4"),
	} {
		require.True(t, store.CreateProject(project))
	}
	return store
}

func projectIn(domainID, id, parentID string) domain.ProjectRecord {
	return domain.ProjectRecord{ID: id, Name: id, DomainID: domainID, ParentID: parentID, Enabled: true}
}

func userGrant(userID, roleID string, target domain.TargetKind, targetID string) domain.Assignment {
	return domain.Assignment{
		RoleID: roleID, ActorKind: domain.ActorUser, ActorID: userID, TargetKind: target, TargetID: targetID,
	}
}

func groupGrant(groupID, roleID string, target domain.TargetKind, targetID string) domain.Assignment {
	return domain.Assignment{
		RoleID: roleID, ActorKind: domain.ActorGroup, ActorID: groupID, TargetKind: target, TargetID: targetID,
	}
}

func projectIDs(projects []domain.ProjectRecord) []string {
	var ids []string
	for _, project := range projects {
		ids = append(ids, project.ID)
	}
	return ids
}

func domainIDs(domains []domain.DomainRecord) []string {
	var ids []string
	for _, record := range domains {
		ids = append(ids, record.ID)
	}
	return ids
}

func userIDs(users []domain.UserRecord) []string {
	var ids []string
	for _, user := range users {
		ids = append(ids, user.ID)
	}
	return ids
}

func groupIDs(groups []domain.GroupRecord) []string {
	var ids []string
	for _, group := range groups {
		ids = append(ids, group.ID)
	}
	return ids
}
