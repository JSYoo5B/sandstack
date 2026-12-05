package conformance

import (
	"errors"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roleAssignmentListing struct {
	RoleAssignments []map[string]any `json:"role_assignments"`
}

func listRoleAssignments(env *Env, client *gophercloud.ServiceClient, query string) (int, []map[string]any) {
	var body roleAssignmentListing
	resp, err := client.Get(env.Ctx(), client.ServiceURL("role_assignments")+query, &body, nil)
	if resp != nil && err == nil {
		return resp.StatusCode, body.RoleAssignments
	}
	var coded gophercloud.ErrUnexpectedResponseCode
	if errors.As(err, &coded) {
		return coded.Actual, nil
	}
	return 0, nil
}

func assignmentLinks(assignments []map[string]any) []string {
	var keys []string
	for _, assignment := range assignments {
		links, _ := assignment["links"].(map[string]any)
		for key := range links {
			keys = append(keys, key)
		}
	}
	return keys
}

func identityRoleAssignments(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	admin := fixture.admin
	system := env.AdminSystem().Identity()
	parent := fixture.project(t, "assignment-parent", "")
	child := fixture.project(t, "assignment-child", parent)
	user := fixture.user(t, "assignment")
	group := fixture.group(t, "assignment", user)
	for _, path := range [][]string{
		{"projects", parent, "groups", group, "roles", fixture.memberID},
		{"OS-INHERIT", "projects", parent, "users", user, "roles", fixture.readerID, "inherited_to_projects"},
		{"system", "users", user, "roles", fixture.readerID},
	} {
		require.Equal(t, http.StatusNoContent, fixture.status(system, http.MethodPut, path...), "%v", path)
	}

	status, byUser := listRoleAssignments(env, admin, "?user.id="+user+"&scope.project.id="+parent)
	assert.Equal(t, http.StatusOK, status)
	assert.Len(t, byUser, 1)
	status, byGroup := listRoleAssignments(env, admin, "?group.id="+group)
	assert.Equal(t, http.StatusOK, status)
	assert.Len(t, byGroup, 1)
	status, bySystem := listRoleAssignments(env, system, "?user.id="+user+"&scope.system=all&include_names")
	assert.Equal(t, http.StatusOK, status)
	assert.Len(t, bySystem, 1)

	effective, names := true, true
	pages, err := roles.ListAssignments(admin, roles.ListAssignmentsOpts{
		UserID: user, ScopeProjectID: child, Effective: &effective, IncludeNames: &names,
	}).AllPages(env.Ctx())
	require.NoError(t, err)
	inherited, err := roles.ExtractRoleAssignments(pages)
	require.NoError(t, err)
	require.Len(t, inherited, 1)
	assert.Equal(t, "reader", inherited[0].Role.Name)
	status, viaGroup := listRoleAssignments(env, admin,
		"?user.id="+user+"&scope.project.id="+parent+"&role.id="+fixture.memberID+"&effective")
	assert.Equal(t, http.StatusOK, status)
	assert.ElementsMatch(t, []string{"assignment", "membership"}, assignmentLinks(viaGroup))
	status, implied := listRoleAssignments(env, admin,
		"?user.id="+user+"&scope.project.id="+parent+"&role.id="+fixture.readerID+"&effective")
	assert.Equal(t, http.StatusOK, status)
	assert.ElementsMatch(t, []string{"assignment", "membership", "prior_role"}, assignmentLinks(implied))
	status, subtree := listRoleAssignments(env, admin,
		"?scope.project.id="+parent+"&include_subtree&role.id="+fixture.readerID)
	assert.Equal(t, http.StatusOK, status)
	assert.Len(t, subtree, 1)

	reader := fixture.user(t, "assignment-reader")
	require.NoError(t, roles.Assign(env.Ctx(), admin, fixture.readerID, roles.AssignOpts{
		UserID: reader, DomainID: fixture.domain,
	}).ExtractErr())
	scoped, err := fixture.token("domain-reader", reader, tokens.Scope{DomainID: fixture.domain})
	require.NoError(t, err)
	domainReader := identityClientWithToken(admin, scoped)
	status, inDomain := listRoleAssignments(env, domainReader, "?user.id="+user)
	assert.Equal(t, http.StatusOK, status)
	assert.Len(t, inDomain, 1)

	member := env.Primary().Identity()
	for _, test := range []struct {
		client *gophercloud.ServiceClient
		query  string
		status int
	}{
		{admin, "?user.id=a&group.id=b", http.StatusBadRequest},
		{admin, "?include_subtree", http.StatusBadRequest},
		{admin, "?scope.domain.id=" + fixture.domain + "&scope.project.id=" + parent, http.StatusBadRequest},
		{admin, "?scope.project.id=" + parent + "&scope.system=all", http.StatusBadRequest},
		{admin, "?group.id=" + group + "&effective", http.StatusBadRequest},
		{admin, "?scope.domain.id=" + fixture.domain + "&effective&scope.OS-INHERIT:inherited_to=projects",
			http.StatusBadRequest},
		{member, "?user.id=" + user, http.StatusForbidden},
		{member, "?scope.project.id=" + env.Name("missing") + "&include_subtree", http.StatusNotFound},
		{member, "?scope.project.id=" + parent + "&include_subtree", http.StatusForbidden},
	} {
		status, _ := listRoleAssignments(env, test.client, test.query)
		assert.Equal(t, test.status, status, test.query)
	}
}
