package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/keypairs"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servergroups"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func computePolicyRoles(t *testing.T, env *Env) {
	reader := env.Reader().Compute()
	member := env.Primary().Compute()
	ctx := env.Ctx()

	pages, err := servers.List(reader, servers.ListOpts{Name: "^" + env.Name("server") + "$"}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := servers.ExtractServers(pages)
	require.NoError(t, err)

	assert.Empty(t, listed)

	_, err = servers.Create(ctx, reader, servers.CreateOpts{
		Name: env.Name("server"), ImageRef: missingComputeID, FlavorRef: tinyFlavorID,
	}, nil).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	groupPages, err := servergroups.List(reader, nil).AllPages(ctx)
	require.NoError(t, err)
	groups, err := servergroups.ExtractServerGroups(groupPages)
	require.NoError(t, err)

	assert.Empty(t, groups)

	_, err = servergroups.Create(ctx, reader, servergroups.CreateOpts{
		Name: env.Name("group"), Policies: []string{"anti-affinity"},
	}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	keyName := env.Name("reader-key")
	created := createKeyPair(t, env, reader, keyName)

	assert.Equal(t, keyName, created.Name)

	require.NoError(t, keypairs.Delete(ctx, reader, keyName, nil).ExtractErr())

	disk := 1
	for _, client := range []*gophercloud.ServiceClient{reader, member} {
		_, err = flavors.Create(ctx, client, flavors.CreateOpts{
			Name: env.Name("flavor"), RAM: 64, VCPUs: 1, Disk: &disk,
		}).Extract()

		assertStatusCode(t, err, http.StatusForbidden)
	}
}

func computeAdminFlavors(t *testing.T, env *Env) {
	admin := env.Admin().Compute()
	admin.Microversion = "2.55"
	primary := env.Primary()
	member := primary.Compute()
	ctx := env.Ctx()
	disk := 1
	private := false

	flavor, err := flavors.Create(ctx, admin, flavors.CreateOpts{
		Name: env.Name("flavor"), RAM: 64, VCPUs: 1, Disk: &disk, IsPublic: &private,
		Description: "conformance flavor",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("flavor "+flavor.ID, func(ctx context.Context) error {
		return flavors.Delete(ctx, admin, flavor.ID).ExtractErr()
	})

	assert.False(t, flavor.IsPublic)
	assert.Equal(t, "conformance flavor", flavor.Description)

	_, err = flavors.Get(ctx, member, flavor.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)

	assert.Empty(t, flavorAccessProjects(t, env, admin, flavor.ID))

	granted, err := flavors.AddAccess(ctx, admin, flavor.ID, flavors.AddAccessOpts{
		Tenant: primary.ProjectID(),
	}).Extract()
	require.NoError(t, err)

	require.Len(t, granted, 1)
	assert.Equal(t, primary.ProjectID(), granted[0].TenantID)
	assert.Equal(t, []string{primary.ProjectID()}, flavorAccessProjects(t, env, admin, flavor.ID))

	visible, err := flavors.Get(ctx, member, flavor.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, flavor.Name, visible.Name)

	specs, err := flavors.CreateExtraSpecs(ctx, admin, flavor.ID, flavors.ExtraSpecsOpts{
		"sscf:tier": "gold", "sscf:zone": "a",
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"sscf:tier": "gold", "sscf:zone": "a"}, specs)

	updated, err := flavors.UpdateExtraSpec(ctx, admin, flavor.ID, flavors.ExtraSpecsOpts{
		"sscf:tier": "silver",
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"sscf:tier": "silver"}, updated)

	read, err := flavors.ListExtraSpecs(ctx, member, flavor.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"sscf:tier": "silver", "sscf:zone": "a"}, read)

	_, err = flavors.CreateExtraSpecs(ctx, member, flavor.ID, flavors.ExtraSpecsOpts{"sscf:tier": "bronze"}).Extract()

	assertStatusCode(t, err, http.StatusForbidden)

	require.NoError(t, flavors.DeleteExtraSpec(ctx, admin, flavor.ID, "sscf:zone").ExtractErr())
	err = flavors.DeleteExtraSpec(ctx, admin, flavor.ID, "sscf:zone").ExtractErr()

	assertStatusCode(t, err, http.StatusNotFound)

	description := "updated flavor"
	described, err := flavors.Update(ctx, admin, flavor.ID, flavors.UpdateOpts{Description: description}).Extract()
	require.NoError(t, err)

	assert.Equal(t, description, described.Description)

	remaining, err := flavors.RemoveAccess(ctx, admin, flavor.ID, flavors.RemoveAccessOpts{
		Tenant: primary.ProjectID(),
	}).Extract()
	require.NoError(t, err)

	assert.Empty(t, remaining)

	_, err = flavors.Get(ctx, member, flavor.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)

	require.NoError(t, flavors.Delete(ctx, admin, flavor.ID).ExtractErr())
	_, err = flavors.Get(ctx, admin, flavor.ID).Extract()

	assertStatusCode(t, err, http.StatusNotFound)
}

func flavorAccessProjects(t *testing.T, env *Env, client *gophercloud.ServiceClient, id string) []string {
	t.Helper()
	pages, err := flavors.ListAccesses(client, id).AllPages(env.Ctx())
	require.NoError(t, err)
	accesses, err := flavors.ExtractAccesses(pages)
	require.NoError(t, err)
	projects := []string{}
	for _, access := range accesses {
		projects = append(projects, access.TenantID)
	}
	return projects
}

func computeAdminAllTenants(t *testing.T, env *Env) {
	fixture := prepareCompute(t, env)
	name := env.Name("server")
	id := bootServer(t, env, fixture, name, nil)
	admin := env.Admin().Compute()
	ctx := env.Ctx()
	projectID := env.Primary().ProjectID()

	assert.Empty(t, serverIDs(t, env, admin, servers.ListOpts{Name: "^" + name + "$"}))
	assert.Equal(t, []string{id}, serverIDs(t, env, admin, servers.ListOpts{
		Name: "^" + name + "$", AllTenants: true,
	}))
	assert.Equal(t, []string{id}, serverIDs(t, env, admin, servers.ListOpts{
		Name: "^" + name + "$", AllTenants: true, TenantID: projectID,
	}))
	assert.Empty(t, serverIDs(t, env, admin, servers.ListOpts{
		Name: "^" + name + "$", AllTenants: true, TenantID: env.Admin().ProjectID(),
	}))

	_, err := admin.Get(ctx, admin.ServiceURL("servers")+"?all_tenants=maybe", nil, nil)

	assertStatusCode(t, err, http.StatusBadRequest)

	_, err = servers.ListSimple(fixture.client, servers.ListOpts{
		Name: "^" + name + "$", AllTenants: true,
	}).AllPages(ctx)

	assertStatusCode(t, err, http.StatusForbidden)

	assert.Equal(t, []string{id}, serverIDs(t, env, fixture.client, servers.ListOpts{
		Name: "^" + name + "$", TenantID: env.Admin().ProjectID(),
	}))
}

func serverIDs(t *testing.T, env *Env, client *gophercloud.ServiceClient, opts servers.ListOpts) []string {
	t.Helper()
	pages, err := servers.ListSimple(client, opts).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := servers.ExtractServers(pages)
	require.NoError(t, err)
	ids := []string{}
	for _, server := range listed {
		ids = append(ids, server.ID)
	}
	return ids
}
