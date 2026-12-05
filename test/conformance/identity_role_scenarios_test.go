package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/roles"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const roleDomainID = "default"

func aliasBootstrapRoles(t *testing.T, env *Env, client *gophercloud.ServiceClient) map[string]string {
	t.Helper()
	ids := map[string]string{}
	env.Quietly(func() {
		pages, err := roles.List(client, nil).AllPages(env.Ctx())
		require.NoError(t, err)
		listed, err := roles.ExtractRoles(pages)
		require.NoError(t, err)
		for _, role := range listed {
			ids[role.Name] = role.ID
		}
	})
	for _, name := range []string{"admin", "manager", "member", "reader", "service"} {
		require.NotEmpty(t, ids[name], "bootstrap role %s", name)
		env.Alias(ids[name], name+"-role")
	}
	return ids
}

func createScenarioRole(t *testing.T, env *Env, client *gophercloud.ServiceClient, opts roles.CreateOpts) *roles.Role {
	t.Helper()
	created, err := roles.Create(env.Ctx(), client, opts).Extract()
	require.NoError(t, err)
	label := opts.Name[len(env.Name("")):]
	env.Alias(created.ID, label)
	env.Cleanup("role "+created.ID, func(ctx context.Context) error {
		mutable := map[roles.Option]any{roles.Immutable: false}
		if _, err := roles.Update(ctx, client, created.ID, roles.UpdateOpts{Options: mutable}).Extract(); err != nil {
			return err
		}
		return roles.Delete(ctx, client, created.ID).ExtractErr()
	})
	return created
}

func listScenarioRoles(t *testing.T, env *Env, client *gophercloud.ServiceClient, opts roles.ListOpts) []string {
	t.Helper()
	pages, err := roles.List(client, opts).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := roles.ExtractRoles(pages)
	require.NoError(t, err)
	ids := []string{}
	for _, role := range listed {
		ids = append(ids, role.ID)
	}
	return ids
}

func identityAdminRoles(t *testing.T, env *Env) {
	client := env.Admin().Identity()
	aliasBootstrapRoles(t, env, client)

	global := createScenarioRole(t, env, client, roles.CreateOpts{
		Name: env.Name("role"), Description: "conformance role", Extra: map[string]any{"team": "qa"},
	})
	scoped := createScenarioRole(t, env, client, roles.CreateOpts{Name: env.Name("domain-role"), DomainID: roleDomainID})
	_, err := roles.Create(env.Ctx(), client, roles.CreateOpts{Name: env.Name("role")}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	shadow, err := roles.Create(env.Ctx(), client, roles.CreateOpts{Name: env.Name("domain-role")}).Extract()
	require.NoError(t, err)
	env.Alias(shadow.ID, "global-domain-role")
	require.NoError(t, roles.Delete(env.Ctx(), client, shadow.ID).ExtractErr())

	_, err = roles.Get(env.Ctx(), client, global.ID).Extract()
	require.NoError(t, err)
	_, err = roles.Get(env.Ctx(), client, scoped.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{global.ID}, listScenarioRoles(t, env, client, roles.ListOpts{Name: env.Name("role")}))
	assert.Equal(t, []string{scoped.ID}, listScenarioRoles(t, env, client, roles.ListOpts{
		DomainID: roleDomainID, Name: env.Name("domain-role"),
	}))
	assert.Empty(t, listScenarioRoles(t, env, client, roles.ListOpts{Name: env.Name("domain-role")}))
	assert.Equal(t, []string{global.ID}, listScenarioRoles(t, env, client, roles.ListOpts{
		Filters: map[string]string{"name__icontains": env.Name("ROLE")},
	}))
	_, err = client.Get(env.Ctx(), client.ServiceURL("roles")+"?name=", nil, nil)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	description := "updated role"
	_, err = roles.Update(env.Ctx(), client, global.ID, roles.UpdateOpts{Description: &description}).Extract()
	require.NoError(t, err)
	_, err = roles.Update(env.Ctx(), client, global.ID, roles.UpdateOpts{
		Extra: map[string]any{"domain_id": roleDomainID},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	_, err = client.Patch(env.Ctx(), client.ServiceURL("roles", global.ID), map[string]any{"role": map[string]any{}},
		nil, &gophercloud.RequestOpts{OkCodes: []int{http.StatusOK}})
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	immutable := map[roles.Option]any{roles.Immutable: true}
	_, err = roles.Update(env.Ctx(), client, scoped.ID, roles.UpdateOpts{Options: immutable}).Extract()
	require.NoError(t, err)
	renamed := env.Name("renamed-role")
	_, err = roles.Update(env.Ctx(), client, scoped.ID, roles.UpdateOpts{Name: renamed}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	err = roles.Delete(env.Ctx(), client, scoped.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	mutable := map[roles.Option]any{roles.Immutable: false}
	_, err = roles.Update(env.Ctx(), client, scoped.ID, roles.UpdateOpts{Options: mutable}).Extract()
	require.NoError(t, err)
	require.NoError(t, roles.Delete(env.Ctx(), client, scoped.ID).ExtractErr())
	require.NoError(t, roles.Delete(env.Ctx(), client, global.ID).ExtractErr())
	_, err = roles.Get(env.Ctx(), client, global.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func identityImpliedRoles(t *testing.T, env *Env) {
	client := env.Admin().Identity()
	bootstrap := aliasBootstrapRoles(t, env, client)

	prior := createScenarioRole(t, env, client, roles.CreateOpts{Name: env.Name("prior-role")})
	implied := createScenarioRole(t, env, client, roles.CreateOpts{Name: env.Name("implied-role")})
	scoped := createScenarioRole(t, env, client, roles.CreateOpts{Name: env.Name("domain-role"), DomainID: roleDomainID})
	implies := func(priorID string) string { return client.ServiceURL("roles", priorID, "implies") }

	_, err := roles.CreateRoleInferenceRule(env.Ctx(), client, prior.ID, implied.ID).Extract()
	require.NoError(t, err)
	_, err = roles.GetRoleInferenceRule(env.Ctx(), client, prior.ID, implied.ID).Extract()
	require.NoError(t, err)
	_, err = client.Head(env.Ctx(), client.ServiceURL("roles", prior.ID, "implies", implied.ID),
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusNoContent}})
	require.NoError(t, err)
	_, err = client.Get(env.Ctx(), implies(prior.ID), nil, nil)
	require.NoError(t, err)
	_, err = roles.CreateRoleInferenceRule(env.Ctx(), client, prior.ID, implied.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	_, err = roles.CreateRoleInferenceRule(env.Ctx(), client, prior.ID, bootstrap["admin"]).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = roles.CreateRoleInferenceRule(env.Ctx(), client, prior.ID, scoped.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	_, err = roles.CreateRoleInferenceRule(env.Ctx(), client, scoped.ID, implied.ID).Extract()
	require.NoError(t, err)
	_, err = roles.CreateRoleInferenceRule(env.Ctx(), client, prior.ID, env.Name("missing-role")).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = roles.ListRoleInferenceRules(env.Ctx(), client).Extract()
	require.NoError(t, err)

	require.NoError(t, roles.DeleteRoleInferenceRule(env.Ctx(), client, prior.ID, implied.ID).ExtractErr())
	_, err = roles.GetRoleInferenceRule(env.Ctx(), client, prior.ID, implied.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	err = roles.DeleteRoleInferenceRule(env.Ctx(), client, prior.ID, implied.ID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	require.NoError(t, roles.Delete(env.Ctx(), client, implied.ID).ExtractErr())
	_, err = client.Get(env.Ctx(), implies(scoped.ID), nil, nil)
	require.NoError(t, err)
	_, err = client.Get(env.Ctx(), implies(implied.ID), nil, nil)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
