package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func adminNetworkClient(t *testing.T, origin, token string) *gophercloud.ServiceClient {
	t.Helper()
	provider := &gophercloud.ProviderClient{HTTPClient: *http.DefaultClient}
	provider.SetToken(token)
	return &gophercloud.ServiceClient{
		ProviderClient: provider,
		Endpoint:       origin + networkPath + "/",
		ResourceBase:   origin + networkPath + "/v2.0/",
		Type:           "network",
	}
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/quotas/requests.go
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/layer3/floatingips/requests.go
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/quotasv2.py#L96-L171
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/db/utils.py#L172-L191
func TestGophercloudAdminManagesNetworksQuotasAndFloatingIPs(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	project := tokenProjectID(t, owner)
	member, err := openstack.NewNetworkV2(owner, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	owned, err := networks.Create(ctx, member, networks.CreateOpts{Name: "member"}).Extract()
	require.NoError(t, err)

	pages, err := networks.List(admin, networks.ListOpts{ProjectID: project}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	allPages, err := networks.List(admin, networks.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	all, err := networks.ExtractNetworks(allPages)
	require.NoError(t, err)
	limit, unlimited := 1, -1
	updated, err := quotas.Update(ctx, admin, project, quotas.UpdateOpts{
		FloatingIP: &limit, Router: &unlimited,
	}).Extract()
	require.NoError(t, err)
	read, err := quotas.Get(ctx, member, project).Extract()
	require.NoError(t, err)
	created, err := floatingips.Create(ctx, admin, floatingips.CreateOpts{
		FloatingNetworkID: externalNetworkID, FloatingIP: "203.0.113.77", ProjectID: project,
	}).Extract()
	require.NoError(t, err)
	_, overQuota := floatingips.Create(ctx, member, floatingips.CreateOpts{
		FloatingNetworkID: externalNetworkID,
	}).Extract()
	require.NoError(t, quotas.Delete(ctx, admin, project).ExtractErr())
	restored, err := quotas.Get(ctx, member, project).Extract()
	require.NoError(t, err)
	missing := quotas.Delete(ctx, admin, project).ExtractErr()

	ids := make([]string, len(listed))
	for i, network := range listed {
		ids[i] = network.ID
	}
	assert.Contains(t, ids, owned.ID)
	allIDs := make([]string, len(all))
	for i, network := range all {
		allIDs[i] = network.ID
	}
	assert.Contains(t, allIDs, owned.ID)
	assert.Contains(t, allIDs, externalNetworkID)
	for _, network := range listed {
		assert.Equal(t, project, network.ProjectID)
	}
	assert.Equal(t, 1, updated.FloatingIP)
	assert.Equal(t, -1, updated.Router)
	assert.Equal(t, updated, read)
	assert.Equal(t, "203.0.113.77", created.FloatingIP)
	assert.Equal(t, project, created.ProjectID)
	assert.True(t, gophercloud.ResponseCodeIs(overQuota, http.StatusConflict), "%v", overQuota)
	assert.Equal(t, 50, restored.FloatingIP)
	assert.Equal(t, 10, restored.Router)
	assert.True(t, gophercloud.ResponseCodeIs(missing, http.StatusNotFound), "%v", missing)
}
