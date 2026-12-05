package conformance

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/trusts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func identityTrusts(t *testing.T, env *Env) {
	fixture := newGrantFixture(t, env)
	admin := fixture.admin
	ctx := env.Ctx()
	project := fixture.project(t, "trust", "")
	trustor := fixture.user(t, "trustor")
	trustee := fixture.user(t, "trustee")
	require.NoError(t, roles.Assign(ctx, admin, fixture.memberID, roles.AssignOpts{
		UserID: trustor, ProjectID: project,
	}).ExtractErr())
	trustorToken, err := fixture.token("trustor", trustor, tokens.Scope{ProjectID: project})
	require.NoError(t, err)
	trustorClient := identityClientWithToken(admin, trustorToken)
	trusteeToken, err := fixture.token("trustee", trustee, tokens.Scope{})
	require.NoError(t, err)
	trusteeClient := identityClientWithToken(admin, trusteeToken)

	created, err := trusts.Create(ctx, trustorClient, trusts.CreateOpts{
		TrustorUserID: trustor, TrusteeUserID: trustee, ProjectID: project,
		Roles: []trusts.Role{{Name: "member"}}, RemainingUses: 2,
	}).Extract()
	require.NoError(t, err)
	env.Alias(created.ID, "trust")
	assert.Equal(t, project, created.ProjectID)
	assert.Equal(t, 2, created.RemainingUses)
	require.Len(t, created.Roles, 1)
	assert.Equal(t, fixture.memberID, created.Roles[0].ID)

	read, err := trusts.Get(ctx, trusteeClient, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, trustee, read.TrusteeUserID)
	pages, err := trusts.ListRoles(trusteeClient, created.ID).AllPages(ctx)
	require.NoError(t, err)
	delegated, err := trusts.ExtractRoles(pages)
	require.NoError(t, err)
	assert.Len(t, delegated, 1)
	_, err = trusts.GetRole(ctx, trusteeClient, created.ID, fixture.adminID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	pages, err = trusts.List(trustorClient, trusts.ListOpts{TrustorUserID: trustor}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := trusts.ExtractTrusts(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)
	assert.Equal(t, http.StatusForbidden, fixture.status(trustorClient, http.MethodGet, "OS-TRUST", "trusts"))
	assert.Equal(t, http.StatusForbidden, fixture.status(trusteeClient, http.MethodDelete,
		"OS-TRUST", "trusts", created.ID))

	result := tokens.Create(ctx, admin, &tokens.AuthOptions{
		UserID: trustee, Password: grantScenarioPassword, Scope: tokens.Scope{TrustID: created.ID},
	})
	require.NoError(t, result.Err)
	trustToken, err := result.ExtractTokenID()
	require.NoError(t, err)
	env.Alias(trustToken, "trust-token")
	var extension trusts.TokenExt
	require.NoError(t, result.ExtractInto(&extension))
	assert.Equal(t, created.ID, extension.Trust.ID)
	assert.False(t, extension.Trust.Impersonation)
	trustClient := identityClientWithToken(admin, trustToken)
	_, err = trusts.Create(ctx, trustClient, trusts.CreateOpts{
		TrustorUserID: trustee, TrusteeUserID: trustor, ProjectID: project,
		Roles: []trusts.Role{{Name: "member"}},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	require.NoError(t, trusts.Delete(ctx, trustorClient, created.ID).ExtractErr())
	err = tokens.Get(ctx, admin, trustToken).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	_, err = trusts.Get(ctx, trustorClient, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
