package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/addressscopes"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/subnetpools"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/subnetpools/requests.go
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/layer3/addressscopes/requests.go
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1366-L1473
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_scope_db.py#L58-L136
func TestGophercloudManagesSubnetPoolsAndAddressScopes(t *testing.T) {
	instance := startServer(t, "")
	clearNetworkDefaults(t, instance)
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	ctx := t.Context()

	scope, err := addressscopes.Create(ctx, client, addressscopes.CreateOpts{Name: "scope", IPVersion: 4}).Extract()
	require.NoError(t, err)
	renamed := "renamed"
	scope, err = addressscopes.Update(ctx, client, scope.ID, addressscopes.UpdateOpts{Name: &renamed}).Extract()
	require.NoError(t, err)
	scopePages, err := addressscopes.List(client, addressscopes.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	listedScopes, err := addressscopes.ExtractAddressScopes(scopePages)
	require.NoError(t, err)
	pool, err := subnetpools.Create(ctx, client, subnetpools.CreateOpts{
		Name: "pool", Prefixes: []string{"10.80.0.0/24", "10.80.1.0/24"}, DefaultPrefixLen: 26,
		MinPrefixLen: 24, AddressScopeID: scope.ID, Description: "pooled",
	}).Extract()
	require.NoError(t, err)
	network, err := networks.Create(ctx, client, networks.CreateOpts{Name: "pooled"}).Extract()
	require.NoError(t, err)
	subnet, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, IPVersion: gophercloud.IPv4, SubnetPoolID: pool.ID,
	}).Extract()
	require.NoError(t, err)
	sized, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, IPVersion: gophercloud.IPv4, SubnetPoolID: pool.ID, Prefixlen: 28,
	}).Extract()
	require.NoError(t, err)
	shownNetwork, err := networks.Get(ctx, client, network.ID).Extract()
	require.NoError(t, err)
	added, err := subnetpools.AddPrefixes(ctx, client, pool.ID, subnetpools.PrefixesOpsOpts{
		Prefixes: []string{"10.80.2.0/24"},
	}).Extract()
	require.NoError(t, err)
	quota := 1024
	updated, err := subnetpools.Update(ctx, client, pool.ID, subnetpools.UpdateOpts{DefaultQuota: &quota}).Extract()
	require.NoError(t, err)
	shownPool, err := subnetpools.Get(ctx, client, pool.ID).Extract()
	require.NoError(t, err)
	inUse := subnetpools.Delete(ctx, client, pool.ID).ExtractErr()
	require.NoError(t, subnets.Delete(ctx, client, subnet.ID).ExtractErr())
	require.NoError(t, subnets.Delete(ctx, client, sized.ID).ExtractErr())
	removed, err := subnetpools.RemovePrefixes(ctx, client, pool.ID, subnetpools.PrefixesOpsOpts{
		Prefixes: []string{"10.80.2.0/24"},
	}).Extract()
	require.NoError(t, err)
	poolPages, err := subnetpools.List(client, subnetpools.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	listedPools, err := subnetpools.ExtractSubnetPools(poolPages)
	require.NoError(t, err)
	require.NoError(t, subnetpools.Delete(ctx, client, pool.ID).ExtractErr())
	require.NoError(t, addressscopes.Delete(ctx, client, scope.ID).ExtractErr())
	_, missing := addressscopes.Get(ctx, client, scope.ID).Extract()

	assert.Equal(t, "renamed", scope.Name)
	assert.Equal(t, 4, scope.IPVersion)
	require.Len(t, listedScopes, 1)
	assert.Equal(t, *scope, listedScopes[0])
	assert.Equal(t, []string{"10.80.0.0/23"}, pool.Prefixes)
	assert.Equal(t, 26, pool.DefaultPrefixLen)
	assert.Equal(t, 24, pool.MinPrefixLen)
	assert.Equal(t, 32, pool.MaxPrefixLen)
	assert.Equal(t, 4, pool.IPversion)
	assert.Equal(t, scope.ID, pool.AddressScopeID)
	assert.Equal(t, "pooled", pool.Description)
	assert.Equal(t, "10.80.0.0/26", subnet.CIDR)
	assert.Equal(t, pool.ID, subnet.SubnetPoolID)
	assert.Equal(t, "10.80.0.1", subnet.GatewayIP)
	assert.Equal(t, "10.80.0.64/28", sized.CIDR)
	assert.Equal(t, []string{"10.80.0.0/23", "10.80.2.0/24"}, added)
	assert.Equal(t, 1024, updated.DefaultQuota)
	assert.Equal(t, 26, updated.DefaultPrefixLen)
	assert.Equal(t, updated.Prefixes, shownPool.Prefixes)
	assert.Equal(t, 1024, shownPool.DefaultQuota)
	assert.Greater(t, shownPool.RevisionNumber, pool.RevisionNumber)
	assert.True(t, gophercloud.ResponseCodeIs(inUse, http.StatusBadRequest), "%v", inUse)
	assert.Equal(t, []string{"10.80.0.0/23"}, removed)
	require.Len(t, listedPools, 1)
	assert.Equal(t, []string{"10.80.0.0/23"}, listedPools[0].Prefixes)
	assert.Contains(t, shownNetwork.Subnets, subnet.ID)
	assert.True(t, gophercloud.ResponseCodeIs(missing, http.StatusNotFound), "%v", missing)
}
