package identity

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

// userGraphStore holds direct, inherited, group, implied, domain and system
// grants on the hierarchy of hierarchyStore.
func userGraphStore(t *testing.T) *Resources {
	t.Helper()
	store := hierarchyStore(t)
	require.True(t, store.CreateDomain(domain.DomainRecord{ID: "d1", Name: "other", Enabled: true}))
	require.True(t, store.CreateProject(projectIn("d1", "q0", "d1")))
	for _, id := range []string{"r0", "r1", "r2", "r3", "r4"} {
		require.True(t, store.CreateRole(domain.RoleRecord{ID: id, Name: id}))
	}
	require.True(t, store.CreateImpliedRole(domain.ImpliedRole{PriorRoleID: "r1", ImpliedRoleID: "r4"}))
	require.True(t, store.CreateGroup(domain.GroupRecord{ID: "g0", Name: "g0", DomainID: "d0"}))
	for _, id := range []string{"u0", "u1"} {
		require.True(t, store.CreateUser(domain.UserRecord{ID: id, Name: id, DomainID: "d0"}))
	}
	require.True(t, store.AddGroupMember("g0", "u0"))
	inherited := func(assignment domain.Assignment) domain.Assignment {
		assignment.Inherited = true
		return assignment
	}
	for _, assignment := range []domain.Assignment{
		groupGrant("g0", "r3", domain.TargetProject, "p2"),
		userGrant("u0", "r0", domain.TargetProject, "p2"),
		inherited(userGrant("u0", "r1", domain.TargetProject, "p0")),
		inherited(groupGrant("g0", "r2", domain.TargetDomain, "d0")),
		userGrant("u0", "r3", domain.TargetDomain, "d1"),
		userGrant("u0", "r2", domain.TargetSystem, domain.SystemAll),
		groupGrant("g0", "r0", domain.TargetSystem, domain.SystemAll),
		userGrant("u1", "r0", domain.TargetProject, "p2"),
		inherited(userGrant("u1", "r2", domain.TargetDomain, "d1")),
	} {
		require.True(t, store.AddAssignment(assignment))
	}
	return store
}

func TestUserAssignmentGraphGivesTheRolesOfTheWholeGraph(t *testing.T) {
	store := userGraphStore(t)
	whole := store.AssignmentGraph()

	for _, user := range []string{"u0", "u1", "missing"} {
		for _, project := range store.ListProjects() {
			part := store.UserAssignmentGraph(user, project.ID)
			assert.Equal(t, whole.ProjectRoleIDs(user, project.ID), part.ProjectRoleIDs(user, project.ID),
				"%s on project %s", user, project.ID)
		}
		for _, id := range []string{"d0", "d1", "missing"} {
			assert.Equal(t, whole.DomainRoleIDs(user, id), store.UserAssignmentGraph(user, id).DomainRoleIDs(user, id),
				"%s on domain %s", user, id)
		}
		assert.Equal(t, whole.SystemRoleIDs(user), store.UserAssignmentGraph(user, "").SystemRoleIDs(user), user)
	}
	assert.ElementsMatch(t, []string{"r0", "r1", "r2", "r3", "r4"}, whole.ProjectRoleIDs("u0", "p2"))
}

func TestUserAssignmentGraphLeavesOutOtherUsersAndProjects(t *testing.T) {
	store := userGraphStore(t)
	before := store.UserAssignmentGraph("u0", "p2")

	for i := range 50 {
		id := fmt.Sprintf("extra%d", i)
		require.True(t, store.CreateProject(projectIn("d0", id, "d0")))
		require.True(t, store.AddAssignment(userGrant("u0", "r0", domain.TargetProject, id)))
		require.True(t, store.CreateUser(domain.UserRecord{ID: id, Name: id, DomainID: "d0"}))
		require.True(t, store.AddGroupMember("g0", id))
		require.True(t, store.AddAssignment(userGrant(id, "r0", domain.TargetProject, "p2")))
	}

	assert.Equal(t, before, store.UserAssignmentGraph("u0", "p2"))
}
