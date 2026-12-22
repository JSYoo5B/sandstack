package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/api/definitions/ip_substring_port_filtering.py#L20-L42
func TestGophercloudSelectsPortByIPSubstringThenBindsItToServer(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	client := resources.service
	create := func(address string) ports.Port {
		t.Helper()
		created, err := ports.Create(t.Context(), client, ports.CreateOpts{
			NetworkID: resources.networkID, Name: "substring choice",
			FixedIPs: []ports.IP{{SubnetID: resources.subnetID, IPAddress: address}},
		}).Extract()
		require.NoError(t, err)
		return *created
	}
	a, b, c := create("10.66.0.10"), create("10.66.0.11"), create("10.66.0.20")
	portStatus := "DOWN"
	list := func(fixedIPs []ports.FixedIPOpts) []ports.Port {
		t.Helper()
		pages, err := ports.List(client, ports.ListOpts{
			NetworkID: resources.networkID, Name: "substring choice", Status: portStatus,
			FixedIPs: fixedIPs, Limit: 1,
		}).AllPages(t.Context())
		require.NoError(t, err)
		found, err := ports.ExtractPorts(pages)
		require.NoError(t, err)
		return found
	}
	prefix := []ports.FixedIPOpts{{IPAddressSubstr: "10.66.0.1", SubnetID: resources.subnetID}}
	assert.ElementsMatch(t, []ports.Port{a, b}, list(prefix))
	assert.ElementsMatch(t, []ports.Port{a, c}, list([]ports.FixedIPOpts{
		{IPAddressSubstr: "0.10"}, {IPAddressSubstr: "0.20"}, {SubnetID: resources.subnetID},
	}))
	assert.ElementsMatch(t, []ports.Port{a, b}, list([]ports.FixedIPOpts{{IPAddressSubstr: "10.66.0.1_"}}))
	assert.ElementsMatch(t, []ports.Port{a, b, c}, list([]ports.FixedIPOpts{{IPAddressSubstr: "10.66.%"}}))
	assert.Empty(t, list([]ports.FixedIPOpts{{IPAddressSubstr: "10.66.0.1", SubnetID: missingNetworkMarker}}))
	parent, err := networks.Get(t.Context(), client, resources.networkID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/network/networks/"+resources.networkID+"/unavailable-detail", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	selected := list([]ports.FixedIPOpts{{IPAddressSubstr: "0.10", SubnetID: resources.subnetID}})
	require.Equal(t, []ports.Port{a}, selected)
	require.Empty(t, selected[0].DeviceID)
	compute, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	server, err := servers.Create(t.Context(), compute, servers.CreateOpts{
		Name: "substring-selected port", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{Port: selected[0].ID}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, compute, server.ID, "ACTIVE")
	bound, err := ports.Get(t.Context(), client, a.ID).Extract()
	require.NoError(t, err)
	want := a
	want.DeviceID, want.DeviceOwner, want.UpdatedAt = server.ID, "compute:nova", bound.UpdatedAt
	want.Status = "ACTIVE"
	portStatus = "ACTIVE"
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(bound))
	assert.Equal(t, []ports.Port{*bound}, list([]ports.FixedIPOpts{{IPAddressSubstr: "0.10"}}))
	_, err = networks.Get(t.Context(), client, resources.networkID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := networks.Get(t.Context(), client, resources.networkID).Extract()
	require.NoError(t, err)
	assert.Equal(t, parent, recovered)
	for _, expected := range []ports.Port{b, c} {
		current, err := ports.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
	extension, err := extensions.Get(t.Context(), client, "ip-substring-filtering").Extract()
	require.NoError(t, err)
	assert.Equal(t, "ip-substring-filtering", extension.Alias)
	assert.Equal(t, "IP address substring filtering", extension.Name)
	assert.Equal(t, "Provides IP address substring filtering when listing ports", extension.Description)
	assert.Equal(t, "2017-11-28T09:00:00-00:00", extension.Updated)
	assert.Empty(t, extension.Links)
}
