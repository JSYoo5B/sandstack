package server_test

import (
	"encoding/json"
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

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/network_ip_availability_details_db.py#L31-L228
func TestNetworkIPAvailabilityDetails(t *testing.T) {
	instance := startServer(t, "")
	adminToken := issueAdminToken(t, instance, "").ID
	headers := map[string]string{"X-Auth-Token": adminToken}
	create := func(path, body string) string {
		status, _, raw := request(t, instance, http.MethodPost, "/network/v2.0/"+path, body, headers)
		require.Equal(t, http.StatusCreated, status, string(raw))
		var created map[string]struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(raw, &created))
		for _, resource := range created {
			return resource.ID
		}
		return ""
	}
	networkID := create("networks", `{"network":{"name":"detailed"}}`)
	subnetID := create("subnets", `{"subnet":{"network_id":"`+networkID+`","ip_version":4,`+
		`"cidr":"10.8.0.0/24","allocation_pools":[{"start":"10.8.0.10","end":"10.8.0.19"}]}}`)
	create("subnets", `{"subnet":{"network_id":"`+networkID+`","ip_version":6,"cidr":"fd00::/64"}}`)
	for _, address := range []string{"10.8.0.10", "10.8.0.200"} {
		create("ports", `{"port":{"network_id":"`+networkID+`","fixed_ips":[{"subnet_id":"`+
			subnetID+`","ip_address":"`+address+`"}]}}`)
	}

	status, _, body := request(t, instance, http.MethodGet,
		"/network/v2.0/network-ip-availabilities?ip_version=4&network_id="+networkID, "", headers)
	_, _, both := request(t, instance, http.MethodGet,
		"/network/v2.0/network-ip-availabilities/"+networkID, "", headers)

	require.Equal(t, http.StatusOK, status, string(body))
	type details struct {
		Details json.RawMessage `json:"ip_availability_details"`
	}
	var shown struct {
		Availabilities []struct {
			details
			Subnets []details `json:"subnet_ip_availability"`
		} `json:"network_ip_availabilities"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	expected := `{"total_ips_in_subnet":254,"total_ips_in_allocation_pool":10,` +
		`"used_ips_in_subnet":2,"used_ips_in_allocation_pool":1}`
	require.Len(t, shown.Availabilities, 1)
	require.Len(t, shown.Availabilities[0].Subnets, 1)
	assert.JSONEq(t, expected, string(shown.Availabilities[0].Details))
	assert.JSONEq(t, expected, string(shown.Availabilities[0].Subnets[0].Details))
	assert.Contains(t, string(both), `"total_ips_in_subnet":18446744073709551616`)
}
