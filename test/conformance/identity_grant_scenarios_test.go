package conformance

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const grantScenarioPassword = "sscf-grant-password"

type grantFixture struct {
	env      *Env
	domain   string
	admin    *gophercloud.ServiceClient
	readerID string
	memberID string
	adminID  string
	manager  string
}

func newGrantFixture(t *testing.T, env *Env) *grantFixture {
	fixture := &grantFixture{env: env, admin: env.Admin().Identity()}
	fixture.domain = env.AdminDomain("grants").ID
	listed, err := tokens.Get(env.Ctx(), fixture.admin, fixture.admin.Token()).ExtractRoles()
	require.NoError(t, err)
	for _, role := range listed {
		switch role.Name {
		case "reader":
			fixture.readerID = role.ID
		case "member":
			fixture.memberID = role.ID
		case "admin":
			fixture.adminID = role.ID
		case "manager":
			fixture.manager = role.ID
		}
	}
	require.NotEmpty(t, fixture.readerID)
	require.NotEmpty(t, fixture.memberID)
	require.NotEmpty(t, fixture.adminID)
	require.NotEmpty(t, fixture.manager)
	return fixture
}

func (f *grantFixture) project(t *testing.T, suffix, parentID string) string {
	created, err := projects.Create(f.env.Ctx(), f.admin, projects.CreateOpts{
		Name: f.env.Name(suffix), DomainID: f.domain, ParentID: parentID,
	}).Extract()
	require.NoError(t, err)
	f.env.Alias(created.ID, suffix+"-project")
	f.env.Cleanup("project "+created.ID, func(ctx context.Context) error {
		return projects.Delete(ctx, f.admin, created.ID).ExtractErr()
	})
	return created.ID
}

func (f *grantFixture) user(t *testing.T, suffix string) string {
	created, err := users.Create(f.env.Ctx(), f.admin, users.CreateOpts{
		Name: f.env.Name(suffix), DomainID: f.domain, Password: grantScenarioPassword,
	}).Extract()
	require.NoError(t, err)
	f.env.Alias(created.ID, suffix+"-user")
	f.env.Cleanup("user "+created.ID, func(ctx context.Context) error {
		return users.Delete(ctx, f.admin, created.ID).ExtractErr()
	})
	return created.ID
}

func (f *grantFixture) group(t *testing.T, suffix string, members ...string) string {
	created, err := groups.Create(f.env.Ctx(), f.admin, groups.CreateOpts{
		Name: f.env.Name(suffix), DomainID: f.domain,
	}).Extract()
	require.NoError(t, err)
	f.env.Alias(created.ID, suffix+"-group")
	f.env.Cleanup("group "+created.ID, func(ctx context.Context) error {
		return groups.Delete(ctx, f.admin, created.ID).ExtractErr()
	})
	for _, member := range members {
		require.NoError(t, users.AddToGroup(f.env.Ctx(), f.admin, created.ID, member).ExtractErr())
	}
	return created.ID
}

func (f *grantFixture) token(label, userID string, scope tokens.Scope) (string, error) {
	result := tokens.Create(f.env.Ctx(), f.admin, &tokens.AuthOptions{
		UserID: userID, Password: grantScenarioPassword, Scope: scope,
	})
	if result.Err != nil {
		return "", result.Err
	}
	id, err := result.ExtractTokenID()
	if err == nil {
		f.env.Alias(id, label+"-token")
	}
	return id, err
}

func (f *grantFixture) status(client *gophercloud.ServiceClient, method string, path ...string) int {
	url := client.ServiceURL(path...)
	opts := &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK, http.StatusNoContent}}
	var resp *http.Response
	var err error
	switch method {
	case http.MethodPut:
		resp, err = client.Put(f.env.Ctx(), url, nil, nil, opts)
	case http.MethodHead:
		resp, err = client.Head(f.env.Ctx(), url, opts)
	case http.MethodDelete:
		resp, err = client.Delete(f.env.Ctx(), url, opts)
	default:
		var body map[string]any
		resp, err = client.Get(f.env.Ctx(), url, &body, opts)
	}
	if resp != nil {
		return resp.StatusCode
	}
	var coded gophercloud.ErrUnexpectedResponseCode
	if errors.As(err, &coded) {
		return coded.Actual
	}
	return 0
}

func identityGrants(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	admin := fixture.admin
	project := fixture.project(t, "grant", "")
	user := fixture.user(t, "grant")
	projectGrant := roles.AssignOpts{UserID: user, ProjectID: project}
	domainGrant := roles.AssignOpts{UserID: user, DomainID: fixture.domain}

	for _, grant := range []roles.AssignOpts{projectGrant, domainGrant} {
		require.NoError(t, roles.Assign(env.Ctx(), admin, fixture.readerID, grant).ExtractErr())
		require.NoError(t, roles.Assign(env.Ctx(), admin, fixture.readerID, grant).ExtractErr())
		assert.NoError(t, roles.Validate(env.Ctx(), admin, fixture.readerID, roles.ValidateOpts(grant)).ExtractErr())
		pages, err := roles.ListAssignmentsOnResource(admin, roles.ListAssignmentsOnResourceOpts(grant)).AllPages(
			env.Ctx())
		require.NoError(t, err)
		listed, err := roles.ExtractRoles(pages)
		require.NoError(t, err)
		require.Len(t, listed, 1)
		assert.Equal(t, "reader", listed[0].Name)
	}
	scoped, err := fixture.token("project-scoped", user, tokens.Scope{ProjectID: project})
	require.NoError(t, err)

	member := env.Primary().Identity()
	assert.Equal(t, http.StatusForbidden, fixture.status(member, http.MethodPut,
		"projects", project, "users", user, "roles", fixture.memberID))
	assert.Equal(t, http.StatusForbidden, fixture.status(member, http.MethodGet,
		"projects", project, "users", user, "roles"))
	assert.Equal(t, http.StatusNotFound, fixture.status(admin, http.MethodPut,
		"projects", project, "users", user, "roles", env.Name("missing-role")))
	assert.Equal(t, http.StatusNotFound, fixture.status(admin, http.MethodPut,
		"projects", project, "users", env.Name("missing-user"), "roles", fixture.readerID))
	assert.Equal(t, http.StatusNotFound, fixture.status(admin, http.MethodPut,
		"domains", env.Name("missing-domain"), "users", user, "roles", fixture.readerID))
	assert.Equal(t, http.StatusNotFound, fixture.status(admin, http.MethodPut,
		"projects", project, "groups", env.Name("missing-group"), "roles", fixture.readerID))

	for _, grant := range []roles.AssignOpts{projectGrant, domainGrant} {
		require.NoError(t, roles.Unassign(env.Ctx(), admin, fixture.readerID, roles.UnassignOpts(grant)).ExtractErr())
		err := roles.Validate(env.Ctx(), admin, fixture.readerID, roles.ValidateOpts(grant)).ExtractErr()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
		err = roles.Unassign(env.Ctx(), admin, fixture.readerID, roles.UnassignOpts(grant)).ExtractErr()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	}
	err = tokens.Get(env.Ctx(), admin, scoped).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	group := fixture.group(t, "grant", user)
	groupGrant := roles.AssignOpts{GroupID: group, ProjectID: project}
	require.NoError(t, roles.Assign(env.Ctx(), admin, fixture.memberID, groupGrant).ExtractErr())
	assert.NoError(t, roles.Validate(env.Ctx(), admin, fixture.memberID, roles.ValidateOpts(groupGrant)).ExtractErr())
	pages, err := roles.ListAssignmentsOnResource(admin, roles.ListAssignmentsOnResourceOpts(groupGrant)).AllPages(
		env.Ctx())
	require.NoError(t, err)
	groupRoles, err := roles.ExtractRoles(pages)
	require.NoError(t, err)
	assert.Len(t, groupRoles, 1)
	viaGroup, err := fixture.token("group-scoped", user, tokens.Scope{ProjectID: project})
	require.NoError(t, err)
	viaGroupRoles, err := tokens.Get(env.Ctx(), admin, viaGroup).ExtractRoles()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"member", "reader"}, tokenRoleNames(viaGroupRoles))
	require.NoError(t, roles.Unassign(env.Ctx(), admin, fixture.memberID, roles.UnassignOpts(groupGrant)).ExtractErr())
	err = tokens.Get(env.Ctx(), admin, viaGroup).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func identityInheritedGrants(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	admin := fixture.admin
	parent := fixture.project(t, "inherit-parent", "")
	child := fixture.project(t, "inherit-child", parent)
	user := fixture.user(t, "inherit")
	domainGrant := []string{"OS-INHERIT", "domains", fixture.domain, "users", user, "roles", fixture.readerID,
		"inherited_to_projects"}
	projectGrant := []string{"OS-INHERIT", "projects", parent, "users", user, "roles", fixture.memberID,
		"inherited_to_projects"}

	assert.Equal(t, http.StatusNoContent, fixture.status(admin, http.MethodPut, domainGrant...))
	assert.Equal(t, http.StatusNoContent, fixture.status(admin, http.MethodHead, domainGrant...))
	assert.Equal(t, http.StatusNoContent, fixture.status(admin, http.MethodGet, domainGrant...))
	assert.Equal(t, http.StatusOK, fixture.status(admin, http.MethodGet,
		"OS-INHERIT", "domains", fixture.domain, "users", user, "roles", "inherited_to_projects"))
	assert.Equal(t, http.StatusOK, fixture.status(admin, http.MethodGet, "domains", fixture.domain, "users", user, "roles"))
	assert.Equal(t, http.StatusNotFound, fixture.status(admin, http.MethodHead,
		"domains", fixture.domain, "users", user, "roles", fixture.readerID))
	_, err := fixture.token("inherited-parent", user, tokens.Scope{ProjectID: parent})
	assert.NoError(t, err)
	_, err = fixture.token("inherited-domain", user, tokens.Scope{DomainID: fixture.domain})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)

	assert.Equal(t, http.StatusNoContent, fixture.status(admin, http.MethodPut, projectGrant...))
	childToken, err := fixture.token("inherited-child", user, tokens.Scope{ProjectID: child})
	require.NoError(t, err)
	inspected, err := tokens.Get(env.Ctx(), admin, childToken).ExtractRoles()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"member", "reader"}, tokenRoleNames(inspected))

	member := env.Primary().Identity()
	assert.Equal(t, http.StatusForbidden, fixture.status(member, http.MethodPut,
		"OS-INHERIT", "domains", env.Name("missing"), "users", env.Name("missing"), "roles", env.Name("missing"),
		"inherited_to_projects"))
	assert.Equal(t, http.StatusNotFound, fixture.status(admin, http.MethodPut,
		"OS-INHERIT", "domains", fixture.domain, "users", user, "roles", env.Name("missing-role"),
		"inherited_to_projects"))

	assert.Equal(t, http.StatusNoContent, fixture.status(admin, http.MethodDelete, projectGrant...))
	assert.Equal(t, http.StatusNoContent, fixture.status(admin, http.MethodDelete, domainGrant...))
	assert.Equal(t, http.StatusNotFound, fixture.status(admin, http.MethodDelete, domainGrant...))
	err = tokens.Get(env.Ctx(), admin, childToken).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func identitySystemGrants(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	admin := env.AdminSystem().Identity()
	user := fixture.user(t, "system")
	grant := roles.AssignOpts{UserID: user, System: true}
	unscoped, err := fixture.token("unscoped", user, tokens.Scope{})
	require.NoError(t, err)
	unscopedClient := identityClientWithToken(admin, unscoped)
	var before map[string]any
	_, err = unscopedClient.Get(env.Ctx(), unscopedClient.ServiceURL("auth", "system"), &before, nil)
	require.NoError(t, err)

	require.NoError(t, roles.Assign(env.Ctx(), admin, fixture.readerID, grant).ExtractErr())
	assert.NoError(t, roles.Validate(env.Ctx(), admin, fixture.readerID, roles.ValidateOpts(grant)).ExtractErr())
	pages, err := roles.ListAssignmentsOnResource(admin, roles.ListAssignmentsOnResourceOpts(grant)).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := roles.ExtractRoles(pages)
	require.NoError(t, err)
	assert.Len(t, listed, 1)
	var after map[string]any
	_, err = unscopedClient.Get(env.Ctx(), unscopedClient.ServiceURL("auth", "system"), &after, nil)
	require.NoError(t, err)
	system, err := fixture.token("system-scoped", user, tokens.Scope{System: true})
	require.NoError(t, err)
	reader := identityClientWithToken(admin, system)
	assert.Equal(t, http.StatusOK, fixture.status(reader, http.MethodGet, "system", "users", user, "roles"))
	assert.Equal(t, http.StatusForbidden, fixture.status(reader, http.MethodPut,
		"system", "users", user, "roles", fixture.memberID))
	assert.Equal(t, http.StatusForbidden, fixture.status(env.Primary().Identity(), http.MethodGet,
		"system", "users", user, "roles"))
	assert.Equal(t, http.StatusNotFound, fixture.status(admin, http.MethodPut,
		"system", "groups", env.Name("missing-group"), "roles", fixture.readerID))

	require.NoError(t, roles.Unassign(env.Ctx(), admin, fixture.readerID, roles.UnassignOpts(grant)).ExtractErr())
	err = roles.Unassign(env.Ctx(), admin, fixture.readerID, roles.UnassignOpts(grant)).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = fixture.token("system-revoked", user, tokens.Scope{System: true})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)
}

func identityDomainScope(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	admin := fixture.admin
	project := fixture.project(t, "managed", "")
	manager := fixture.user(t, "manager")
	member := fixture.user(t, "member")
	_, err := fixture.token("refused-domain", manager, tokens.Scope{DomainID: fixture.domain})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)

	managerGrant := roles.AssignOpts{UserID: manager, DomainID: fixture.domain}
	require.NoError(t, roles.Assign(env.Ctx(), admin, fixture.manager, managerGrant).ExtractErr())
	scoped, err := fixture.token("domain-scoped", manager, tokens.Scope{DomainID: fixture.domain})
	require.NoError(t, err)
	inspected := tokens.Get(env.Ctx(), admin, scoped)
	require.NoError(t, inspected.Err)
	scopedRoles, err := inspected.ExtractRoles()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"manager", "member", "reader"}, tokenRoleNames(scopedRoles))
	domainClient := identityClientWithToken(admin, scoped)
	var domains map[string]any
	_, err = domainClient.Get(env.Ctx(), domainClient.ServiceURL("auth", "domains"), &domains, nil)
	require.NoError(t, err)

	assert.Equal(t, http.StatusNoContent, fixture.status(domainClient, http.MethodPut,
		"projects", project, "users", member, "roles", fixture.memberID))
	assert.Equal(t, http.StatusNoContent, fixture.status(domainClient, http.MethodHead,
		"projects", project, "users", member, "roles", fixture.memberID))
	assert.Equal(t, http.StatusOK, fixture.status(domainClient, http.MethodGet,
		"projects", project, "users", member, "roles"))
	assert.Equal(t, http.StatusForbidden, fixture.status(domainClient, http.MethodPut,
		"projects", project, "users", member, "roles", fixture.adminID))
	_, err = fixture.token("delegated-project", member, tokens.Scope{ProjectID: project})
	assert.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, fixture.status(domainClient, http.MethodDelete,
		"projects", project, "users", member, "roles", fixture.memberID))

	require.NoError(t, roles.Unassign(env.Ctx(), admin, fixture.manager, roles.UnassignOpts(managerGrant)).ExtractErr())
	err = tokens.Get(env.Ctx(), admin, scoped).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
