package conformance

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/applicationcredentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/catalog"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/ec2credentials"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityTokenCatalog(t *testing.T, env *Env) {
	primary := env.Primary()
	identity := primary.Identity()
	credentials := primary.Credentials()

	issued := tokens.Create(env.Ctx(), identity, &credentials.Auth)
	require.NoError(t, issued.Err)
	tokenID, err := issued.ExtractTokenID()
	require.NoError(t, err)
	user, err := issued.ExtractUser()
	require.NoError(t, err)
	project, err := issued.ExtractProject()
	require.NoError(t, err)
	roles, err := issued.ExtractRoles()
	require.NoError(t, err)

	assert.NotEmpty(t, tokenID)
	assert.Equal(t, primary.UserID(), user.ID)
	assert.Equal(t, primary.ProjectID(), project.ID)
	assert.Contains(t, tokenRoleNames(roles), "member")
	assert.Contains(t, tokenRoleNames(roles), "reader")

	pages, err := catalog.List(identity).AllPages(env.Ctx())
	require.NoError(t, err)
	entries, err := catalog.ExtractServiceCatalog(pages)
	require.NoError(t, err)

	types := map[string]bool{}
	for _, entry := range entries {
		types[entry.Type] = true
	}
	for _, required := range []string{"identity", "compute", "image", "network"} {
		assert.True(t, types[required], "catalog lacks %s", required)
	}

	pages, err = projects.ListAvailable(identity).AllPages(env.Ctx())
	require.NoError(t, err)
	available, err := projects.ExtractProjects(pages)
	require.NoError(t, err)

	var projectIDs []string
	for _, listed := range available {
		projectIDs = append(projectIDs, listed.ID)
	}
	assert.Contains(t, projectIDs, primary.ProjectID())

	inspected := tokens.Get(env.Ctx(), identity, tokenID)
	inspectedUser, err := inspected.ExtractUser()
	require.NoError(t, err)
	assert.Equal(t, primary.UserID(), inspectedUser.ID)
	valid, err := tokens.Validate(env.Ctx(), identity, tokenID)
	require.NoError(t, err)
	assert.True(t, valid)

	self, err := users.Get(env.Ctx(), identity, primary.UserID()).Extract()
	require.NoError(t, err)
	assert.Equal(t, primary.UserID(), self.ID)
	own, err := projects.Get(env.Ctx(), identity, primary.ProjectID()).Extract()
	require.NoError(t, err)
	assert.Equal(t, primary.ProjectID(), own.ID)
	pages, err = users.ListProjects(identity, primary.UserID()).AllPages(env.Ctx())
	require.NoError(t, err)
	memberships, err := projects.ExtractProjects(pages)
	require.NoError(t, err)
	projectIDs = nil
	for _, listed := range memberships {
		projectIDs = append(projectIDs, listed.ID)
	}
	assert.Contains(t, projectIDs, primary.ProjectID())

	require.NoError(t, tokens.Revoke(env.Ctx(), identity, tokenID).Err)
	valid, err = tokens.Validate(env.Ctx(), identity, tokenID)
	assert.NoError(t, err)
	assert.False(t, valid)
	_, err = tokens.Get(env.Ctx(), identity, tokenID).ExtractUser()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func identityApplicationCredentials(t *testing.T, env *Env) {
	primary := env.Primary()
	identity := primary.Identity()
	userID := primary.UserID()
	expiresAt := time.Date(2099, time.January, 1, 0, 0, 0, 0, time.UTC)

	created, err := applicationcredentials.Create(env.Ctx(), identity, userID, applicationcredentials.CreateOpts{
		Name:        env.Name("appcred"),
		Description: "conformance application credential",
		Roles:       []applicationcredentials.Role{{Name: "member"}},
		ExpiresAt:   &expiresAt,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("delete application credential", func(ctx context.Context) error {
		return applicationcredentials.Delete(ctx, identity, userID, created.ID).ExtractErr()
	})
	readerOnly, err := applicationcredentials.Create(env.Ctx(), identity, userID, applicationcredentials.CreateOpts{
		Name:  env.Name("appcred-reader"),
		Roles: []applicationcredentials.Role{{Name: "reader"}},
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("delete reader application credential", func(ctx context.Context) error {
		return applicationcredentials.Delete(ctx, identity, userID, readerOnly.ID).ExtractErr()
	})

	assert.ElementsMatch(t, []string{"member", "reader"}, credentialRoleNames(created.Roles))
	assert.Equal(t, []string{"reader"}, credentialRoleNames(readerOnly.Roles))

	read, err := applicationcredentials.Get(env.Ctx(), identity, userID, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.Name, read.Name)
	pages, err := applicationcredentials.List(identity, userID, applicationcredentials.ListOpts{
		Name: created.Name,
	}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := applicationcredentials.ExtractApplicationCredentials(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)

	delegated := tokens.Create(env.Ctx(), identity, &tokens.AuthOptions{
		ApplicationCredentialID:     readerOnly.ID,
		ApplicationCredentialSecret: readerOnly.Secret,
	})
	require.NoError(t, delegated.Err)
	delegatedRoles, err := delegated.ExtractRoles()
	require.NoError(t, err)
	assert.Equal(t, []string{"reader"}, tokenRoleNames(delegatedRoles))

	_, err = applicationcredentials.Create(env.Ctx(), identity, userID, applicationcredentials.CreateOpts{
		Name:  env.Name("appcred-unknown"),
		Roles: []applicationcredentials.Role{{Name: env.Name("missing-role")}},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = applicationcredentials.Create(env.Ctx(), identity, userID, applicationcredentials.CreateOpts{
		Name: created.Name,
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	require.NoError(t, applicationcredentials.Delete(env.Ctx(), identity, userID, created.ID).ExtractErr())
	_, err = applicationcredentials.Get(env.Ctx(), identity, userID, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func identityEC2Credentials(t *testing.T, env *Env) {
	primary := env.Primary()
	identity := primary.Identity()
	userID := primary.UserID()

	created, err := ec2credentials.Create(env.Ctx(), identity, userID, ec2credentials.CreateOpts{
		TenantID: primary.ProjectID(),
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("delete EC2 credential", func(ctx context.Context) error {
		return ec2credentials.Delete(ctx, identity, userID, created.Access).ExtractErr()
	})

	assert.Equal(t, userID, created.UserID)
	assert.Equal(t, primary.ProjectID(), created.TenantID)
	assert.NotEmpty(t, created.Secret)

	read, err := ec2credentials.Get(env.Ctx(), identity, userID, created.Access).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.Access, read.Access)

	require.NoError(t, ec2credentials.Delete(env.Ctx(), identity, userID, created.Access).ExtractErr())
	_, err = ec2credentials.Get(env.Ctx(), identity, userID, created.Access).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func identityErrors(t *testing.T, env *Env) {
	primary := env.Primary()
	alt := env.Alt()
	identity := primary.Identity()

	wrongPassword := primary.Credentials().Auth
	wrongPassword.Password = env.Name("wrong-password")
	wrongPassword.TokenID = ""
	err := tokens.Create(env.Ctx(), identity, &wrongPassword).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)

	foreignScope := primary.Credentials().Auth
	foreignScope.TokenID = ""
	foreignScope.TenantName = ""
	foreignScope.TenantID = alt.ProjectID()
	foreignScope.Scope = nil
	err = tokens.Create(env.Ctx(), identity, &foreignScope).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusUnauthorized), "%v", err)

	_, err = users.Get(env.Ctx(), identity, alt.UserID()).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = projects.Get(env.Ctx(), identity, alt.ProjectID()).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = users.ListProjects(identity, alt.UserID()).AllPages(env.Ctx())
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = applicationcredentials.List(identity, alt.UserID(), nil).AllPages(env.Ctx())
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = applicationcredentials.Create(env.Ctx(), identity, alt.UserID(), applicationcredentials.CreateOpts{
		Name: env.Name("foreign-appcred"),
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
}

func tokenRoleNames(roles []tokens.Role) []string {
	names := make([]string, 0, len(roles))
	for _, role := range roles {
		names = append(names, role.Name)
	}
	return names
}

func credentialRoleNames(roles []applicationcredentials.Role) []string {
	names := make([]string, 0, len(roles))
	for _, role := range roles {
		names = append(names, role.Name)
	}
	return names
}
