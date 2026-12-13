package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listServersWith(t *testing.T, client *gophercloud.ServiceClient, opts servers.ListOpts) []servers.Server {
	t.Helper()
	pages, err := servers.List(client, opts).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := servers.ExtractServers(pages)
	require.NoError(t, err)
	return listed
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L192-L366
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/servers.py#L59-L97
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L355-L388
func TestGophercloudAdministratorListsServersInAllProjects(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	foreign, foreignProject := bootSecondProjectServer(t, instance, "foreign-web")
	admin := adminComputeClient(t, instance, "")
	member, err := openstack.NewComputeV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	everything := listServersWith(t, admin, servers.ListOpts{AllTenants: true})
	scoped := listServersWith(t, admin, servers.ListOpts{AllTenants: true, TenantID: foreignProject})
	own := listServersWith(t, admin, servers.ListOpts{})
	_, refused := servers.List(member, servers.ListOpts{AllTenants: true}).AllPages(t.Context())

	projects := map[string]string{}
	for _, server := range everything {
		projects[server.ID] = server.TenantID
		assert.Equal(t, "sandstack", server.Host)
	}
	assert.Len(t, projects, 2)
	assert.Equal(t, foreignProject, projects[foreign])
	assert.Contains(t, projects, fixtureServerID)
	require.Len(t, scoped, 1)
	assert.Equal(t, foreign, scoped[0].ID)
	assert.Empty(t, own)
	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusForbidden), "%v", refused)
}
