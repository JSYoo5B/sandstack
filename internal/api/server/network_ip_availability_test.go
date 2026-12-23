package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/networkipavailabilities"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/network_ip_availability.py
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/network_ip_availability_db.py#L53-L182
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/conf/policies/network_ip_availability.py#L23-L47
func TestNetworkIPAvailability(t *testing.T) {
	instance := startServer(t, "")
	eo := gophercloud.EndpointOpts{Region: "RegionOne"}
	member, err := openstack.NewNetworkV2(authenticate(t, instance), eo)
	require.NoError(t, err)
	adminToken := issueAdminToken(t, instance, "").ID
	admin := &gophercloud.ServiceClient{
		ProviderClient: &gophercloud.ProviderClient{TokenID: adminToken},
		Endpoint:       member.Endpoint, ResourceBase: member.ResourceBase, Type: "network",
	}
	ctx := t.Context()
	network, err := networks.Create(ctx, member, networks.CreateOpts{Name: "counted"}).Extract()
	require.NoError(t, err)
	v4, err := subnets.Create(ctx, member, subnets.CreateOpts{
		NetworkID: network.ID, Name: "v4", CIDR: "10.9.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	_, err = ports.Create(ctx, member, ports.CreateOpts{
		NetworkID: network.ID, FixedIPs: []ports.IP{{SubnetID: v4.ID}},
	}).Extract()
	require.NoError(t, err)

	found, err := networkipavailabilities.Get(ctx, admin, network.ID).Extract()
	require.NoError(t, err)
	pages, err := networkipavailabilities.List(admin, networkipavailabilities.ListOpts{
		NetworkName: "counted", IPVersion: "4",
	}).AllPages(ctx)
	require.NoError(t, err)
	filtered, err := networkipavailabilities.ExtractNetworkIPAvailabilities(pages)
	require.NoError(t, err)
	pages, err = networkipavailabilities.List(member, nil).AllPages(ctx)
	require.NoError(t, err)
	hidden, err := networkipavailabilities.ExtractNetworkIPAvailabilities(pages)
	require.NoError(t, err)
	_, refused := networkipavailabilities.Get(ctx, member, network.ID).Extract()
	status, _, body := request(t, instance, http.MethodGet,
		"/network/v2.0/network-ip-availabilities/unknown", "", map[string]string{"X-Auth-Token": adminToken})

	assert.Equal(t, "counted", found.NetworkName)
	assert.Equal(t, network.ProjectID, found.ProjectID)
	assert.Equal(t, network.ProjectID, found.TenantID)
	assert.Equal(t, "1", found.UsedIPs)
	assert.Equal(t, "253", found.TotalIPs)
	require.Len(t, found.SubnetIPAvailabilities, 1)
	require.Len(t, filtered, 1)
	assert.Equal(t, "253", filtered[0].TotalIPs)
	require.Len(t, filtered[0].SubnetIPAvailabilities, 1)
	assert.Equal(t, networkipavailabilities.SubnetIPAvailability{
		SubnetID: v4.ID, SubnetName: "v4", CIDR: "10.9.0.0/24", IPVersion: 4, TotalIPs: "253", UsedIPs: "1",
	}, filtered[0].SubnetIPAvailabilities[0])
	assert.Empty(t, hidden)
	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusNotFound), "%v", refused)
	assert.Equal(t, http.StatusNotFound, status)
	assert.JSONEq(t, `{"NeutronError":{"type":"NetworkNotFound",
		"message":"Network unknown could not be found.","detail":""}}`, string(body))
}

// https://github.com/openstack/neutron/blob/93b49a8f/neutron/db/network_ip_availability_db.py#L120-L182
func TestNetworkIPAvailabilityIPv6(t *testing.T) {
	instance := startServer(t, "")
	eo := gophercloud.EndpointOpts{Region: "RegionOne"}
	member, err := openstack.NewNetworkV2(authenticate(t, instance), eo)
	require.NoError(t, err)
	ctx := t.Context()
	network, err := networks.Create(ctx, member, networks.CreateOpts{Name: "six"}).Extract()
	require.NoError(t, err)
	v6, err := subnets.Create(ctx, member, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "2001:db8::/48", IPVersion: gophercloud.IPv6,
	}).Extract()
	require.NoError(t, err)
	adminAuth := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}

	status, _, body := request(t, instance, http.MethodGet,
		"/network/v2.0/network-ip-availabilities?ip_version=6", "", adminAuth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"total_ips":1208925819614629174706175`)
	assert.Contains(t, string(body), `"subnet_id":"`+v6.ID+`"`)
	assert.Contains(t, string(body), `"ip_version":6`)
}
