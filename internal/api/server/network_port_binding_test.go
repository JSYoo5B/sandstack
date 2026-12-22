package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/portsbinding"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/trunks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type boundPort struct {
	ports.Port
	portsbinding.PortsBindingExt
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/portbindings.py#L198-L241
func TestGophercloudBindsPortsToTheComputeHost(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	client := clients.network
	ctx := t.Context()
	_, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: fixtureNetworkID, CIDR: "10.20.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	admin := &gophercloud.ServiceClient{
		ProviderClient: &gophercloud.ProviderClient{TokenID: issueAdminToken(t, instance, "").ID},
		Endpoint:       instance.URL + "/network/", ResourceBase: instance.URL + "/network/v2.0/",
	}
	ids := createTrunkPorts(t, client, 1)
	trunk, err := trunks.Create(ctx, client, trunks.CreateOpts{PortID: ids[0]}).Extract()
	require.NoError(t, err)
	show := func() boundPort {
		var port boundPort
		require.NoError(t, ports.Get(ctx, admin, ids[0]).ExtractInto(&port))
		return port
	}
	unbound := show()

	server, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "bound", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{Port: ids[0]}},
	}, nil).Extract()
	require.NoError(t, err)
	bound := show()
	var asMember boundPort
	require.NoError(t, ports.Get(ctx, client, ids[0]).ExtractInto(&asMember))
	active, err := trunks.Get(ctx, client, trunk.ID).Extract()
	require.NoError(t, err)
	inUse := trunks.Delete(ctx, client, trunk.ID).ExtractErr()
	require.NoError(t, servers.Delete(ctx, clients.compute, server.ID).ExtractErr())
	released := show()
	require.NoError(t, trunks.Delete(ctx, client, trunk.ID).ExtractErr())

	assert.Equal(t, "unbound", unbound.VIFType)
	assert.Empty(t, unbound.HostID)
	assert.Equal(t, "normal", unbound.VNICType)
	assert.Equal(t, "sandstack", bound.HostID)
	assert.Equal(t, "ovs", bound.VIFType)
	assert.Equal(t, map[string]any{"port_filter": true, "connectivity": "l2"}, bound.VIFDetails)
	assert.Equal(t, portsbinding.PortsBindingExt{VNICType: "normal"}, asMember.PortsBindingExt)
	assert.Equal(t, "ACTIVE", active.Status)
	assert.True(t, gophercloud.ResponseCodeIs(inUse, http.StatusConflict), "%v", inUse)
	assert.Equal(t, "unbound", released.VIFType)
	assert.Empty(t, released.HostID)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/plugins/ml2/plugin.py#L592-L629
func TestNeutronPortBindingUpdates(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	path := "/network/v2.0/ports/" + createTrunkPorts(t, client, 1)[0]
	update := func(body string) (int, []byte) {
		status, _, response := request(t, instance, http.MethodPut, path,
			`{"port":{`+body+`}}`, auth)
		return status, response
	}

	memberStatus, _, _ := request(t, instance, http.MethodPut, path,
		`{"port":{"binding:host_id":"sandstack"}}`, map[string]string{"X-Auth-Token": provider.Token()})
	hostStatus, _ := update(`"binding:host_id":"elsewhere"`)
	_, _, failed := request(t, instance, http.MethodGet,
		path+"?fields=binding:host_id&fields=binding:vif_type&fields=binding:vif_details", "", auth)
	vnicStatus, vnicBody := update(`"binding:vnic_type":"wrong"`)
	profileStatus, profileBody := update(`"binding:profile":"text"`)

	assert.Equal(t, http.StatusForbidden, memberStatus)
	assert.Equal(t, http.StatusOK, hostStatus)
	assert.JSONEq(t, `{"port":{"binding:host_id":"elsewhere","binding:vif_type":"binding_failed",`+
		`"binding:vif_details":{}}}`, string(failed))
	assert.Equal(t, http.StatusBadRequest, vnicStatus)
	assert.Contains(t, string(vnicBody), "Invalid input for binding:vnic_type. Reason: 'wrong' is not in ['normal', ")
	assert.Equal(t, http.StatusBadRequest, profileStatus)
	assert.JSONEq(t, neutronErrorBody("HTTPBadRequest",
		"Invalid input for binding:profile. Reason: 'text' is not a dictionary."), string(profileBody))
}
