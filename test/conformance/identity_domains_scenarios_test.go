package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/domains"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/projects"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/users"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityAdminDomains(t *testing.T, env *Env) {
	admin := env.Admin()
	identity := admin.Identity()
	ctx := env.Ctx()
	enabled, disabled := true, false
	isolated := env.AdminDomain("domains")

	read, err := domains.Get(ctx, identity, isolated.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, isolated.Name, read.Name)
	assert.True(t, read.Enabled)
	description := "conformance domain"
	updated, err := domains.Update(ctx, identity, isolated.ID, domains.UpdateOpts{
		Description: &description,
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, description, updated.Description)
	pages, err := domains.List(identity, domains.ListOpts{Name: isolated.Name}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := domains.ExtractDomains(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, isolated.ID, listed[0].ID)
	pages, err = domains.List(identity, domains.ListOpts{Name: isolated.Name, Enabled: &disabled}).AllPages(ctx)
	require.NoError(t, err)
	listed, err = domains.ExtractDomains(pages)
	require.NoError(t, err)
	assert.Empty(t, listed)
	_, err = domains.Create(ctx, identity, domains.CreateOpts{Name: isolated.Name}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	_, err = domains.Update(ctx, identity, isolated.ID, domains.UpdateOpts{}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	err = domains.Delete(ctx, identity, isolated.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)

	project, err := projects.Create(ctx, identity, projects.CreateOpts{
		Name: env.Name("domain-project"), DomainID: isolated.ID,
	}).Extract()
	require.NoError(t, err)
	env.Alias(project.ID, "domain-project")
	env.Cleanup("project "+project.ID, func(ctx context.Context) error {
		return projects.Delete(ctx, identity, project.ID).ExtractErr()
	})
	password := env.Name("password")
	user, err := users.Create(ctx, identity, users.CreateOpts{
		Name: env.Name("domain-user"), DomainID: isolated.ID, Password: password,
	}).Extract()
	require.NoError(t, err)
	env.Alias(user.ID, "domain-user")
	env.Cleanup("user "+user.ID, func(ctx context.Context) error {
		return users.Delete(ctx, identity, user.ID).ExtractErr()
	})
	require.NoError(t, roles.Assign(ctx, identity, admin.memberRoleID(t), roles.AssignOpts{
		UserID: user.ID, ProjectID: project.ID,
	}).ExtractErr())
	options := gophercloud.AuthOptions{
		IdentityEndpoint: admin.Credentials().Auth.IdentityEndpoint,
		UserID:           user.ID,
		Password:         password,
		Scope:            &gophercloud.AuthScope{ProjectID: project.ID},
	}
	var userToken string
	env.Quietly(func() {
		provider, err := openstack.AuthenticatedClient(ctx, options)
		require.NoError(t, err)
		userToken = provider.Token()
	})
	require.NoError(t, tokens.Get(ctx, identity, userToken).Err)

	_, err = domains.Update(ctx, identity, isolated.ID, domains.UpdateOpts{Enabled: &disabled}).Extract()
	require.NoError(t, err)
	err = tokens.Get(ctx, identity, userToken).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = domains.Update(ctx, identity, isolated.ID, domains.UpdateOpts{Enabled: &enabled}).Extract()
	require.NoError(t, err)
	assert.NoError(t, tokens.Get(ctx, identity, userToken).Err)

	_, err = domains.Update(ctx, identity, isolated.ID, domains.UpdateOpts{Enabled: &disabled}).Extract()
	require.NoError(t, err)
	require.NoError(t, domains.Delete(ctx, identity, isolated.ID).ExtractErr())
	_, err = domains.Get(ctx, identity, isolated.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = projects.Get(ctx, identity, project.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = users.Get(ctx, identity, user.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	err = tokens.Get(ctx, identity, userToken).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
