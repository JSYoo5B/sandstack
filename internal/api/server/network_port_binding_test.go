package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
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

// https://github.com/openstack/nova/blob/441df85828cd14d4de5aa8ab8a1b0b4e8c3a3f0e/nova/network/neutron.py#L266-L270
func TestNeutronPortStatusAndFailedServerBinding(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	client := clients.network
	ctx := t.Context()
	_, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: fixtureNetworkID, CIDR: "10.20.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	ids := createTrunkPorts(t, client, 3)
	auth := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	setPort := func(id, body string) {
		status, _, response := request(t, instance, http.MethodPut, "/network/v2.0/ports/"+id,
			`{"port":{`+body+`}}`, auth)
		require.Equal(t, http.StatusOK, status, string(response))
	}
	show := func(id string) boundPort {
		var port boundPort
		require.NoError(t, ports.Get(ctx, client, id).ExtractInto(&port))
		return port
	}
	boot := func(name, portID string) *servers.Server {
		created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
			Name: name, ImageRef: fixtureImageID, FlavorRef: "1",
			Networks: []servers.Network{{Port: portID}},
		}, nil).Extract()
		require.NoError(t, err)
		server, err := servers.Get(ctx, clients.compute, created.ID).Extract()
		require.NoError(t, err)
		return server
	}
	setPort(ids[1], `"binding:vnic_type":"baremetal"`)
	setPort(ids[2], `"binding:vnic_type":"baremetal"`)

	unbound := show(ids[0])
	server := boot("wired", ids[0])
	wired := show(ids[0])
	setPort(ids[0], `"admin_state_up":false`)
	disabled := show(ids[0])
	failed := boot("unwired", ids[1])
	released := show(ids[1])
	attachStatus, _, attachBody := request(t, instance, http.MethodPost,
		"/compute/v2.1/servers/"+server.ID+"/os-interface",
		`{"interfaceAttachment":{"port_id":"`+ids[2]+`"}}`, map[string]string{"X-Auth-Token": client.Token()})
	leftover := show(ids[2])

	assert.Equal(t, "DOWN", unbound.Status)
	assert.Equal(t, "ACTIVE", wired.Status)
	assert.Equal(t, "DOWN", disabled.Status)
	assert.Equal(t, "ERROR", failed.Status)
	assert.Equal(t, "Build of instance "+failed.ID+" aborted: Failed to allocate the network(s), not rescheduling.",
		failed.Fault.Message)
	assert.Empty(t, released.DeviceID)
	assert.Equal(t, "DOWN", released.Status)
	assert.Equal(t, http.StatusInternalServerError, attachStatus, string(attachBody))
	assert.Equal(t, server.ID, leftover.DeviceID)
	assert.Equal(t, "DOWN", leftover.Status)
}

// https://github.com/openstack/nova/blob/441df85828cd14d4de5aa8ab8a1b0b4e8c3a3f0e/nova/compute/manager.py#L7346-L7349
func TestShelveUnbindsServerPortsUntilUnshelve(t *testing.T) {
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
	id := createTrunkPorts(t, client, 1)[0]
	server, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "shelved", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{Port: id}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, server.ID, "ACTIVE")
	show := func() boundPort {
		var port boundPort
		require.NoError(t, ports.Get(ctx, admin, id).ExtractInto(&port))
		return port
	}

	require.NoError(t, servers.Shelve(ctx, clients.compute, server.ID).ExtractErr())
	shelved := show()
	require.NoError(t, servers.Unshelve(ctx, clients.compute, server.ID, servers.UnshelveOpts{}).ExtractErr())
	unshelved := show()

	assert.Equal(t, server.ID, shelved.DeviceID)
	assert.Equal(t, "compute:nova", shelved.DeviceOwner)
	assert.Empty(t, shelved.HostID)
	assert.Equal(t, "unbound", shelved.VIFType)
	assert.Equal(t, "DOWN", shelved.Status)
	assert.Equal(t, "sandstack", unshelved.HostID)
	assert.Equal(t, "ovs", unshelved.VIFType)
	assert.Equal(t, "ACTIVE", unshelved.Status)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/rpc/server.py#L127-L193
func TestTrunkSubportsFollowTheParentBinding(t *testing.T) {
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
	ids := createTrunkPorts(t, client, 4)
	status, _, body := request(t, instance, http.MethodPut, "/network/v2.0/ports/"+ids[3],
		`{"port":{"binding:vnic_type":"baremetal"}}`, map[string]string{"X-Auth-Token": client.Token()})
	require.Equal(t, http.StatusOK, status, string(body))
	subPort := func(index int) trunks.Subport {
		return trunks.Subport{PortID: ids[index], SegmentationType: "vlan", SegmentationID: 100 + index}
	}
	trunk, err := trunks.Create(ctx, client, trunks.CreateOpts{
		PortID: ids[0], Subports: []trunks.Subport{subPort(1)},
	}).Extract()
	require.NoError(t, err)
	show := func(index int) boundPort {
		var port boundPort
		require.NoError(t, ports.Get(ctx, admin, ids[index]).ExtractInto(&port))
		return port
	}
	add := func(index int) (*trunks.Trunk, error) {
		return trunks.AddSubports(ctx, client, trunk.ID, trunks.AddSubportsOpts{
			Subports: []trunks.Subport{subPort(index)},
		}).Extract()
	}

	server, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "trunked", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{Port: ids[0]}},
	}, nil).Extract()
	require.NoError(t, err)
	booted := show(1)
	added, err := add(2)
	require.NoError(t, err)
	hotAdded := show(2)
	failed, err := add(3)
	require.NoError(t, err)
	unwired := show(3)
	_, refused := add(3)
	removed, err := trunks.RemoveSubports(ctx, client, trunk.ID, trunks.RemoveSubportsOpts{
		Subports: []trunks.RemoveSubport{{PortID: ids[3]}, {PortID: ids[2]}},
	}).Extract()
	require.NoError(t, err)
	detached := show(2)
	require.NoError(t, servers.Delete(ctx, clients.compute, server.ID).ExtractErr())
	released, err := trunks.Get(ctx, client, trunk.ID).Extract()
	require.NoError(t, err)
	leftover := show(1)

	assert.Equal(t, "sandstack", booted.HostID)
	assert.Equal(t, "trunk:subport", booted.DeviceOwner)
	assert.Empty(t, booted.DeviceID)
	assert.Equal(t, "ACTIVE", booted.Status)
	assert.Equal(t, "ACTIVE", added.Status)
	assert.Equal(t, "ACTIVE", hotAdded.Status)
	assert.Equal(t, "ERROR", failed.Status)
	assert.Equal(t, "binding_failed", unwired.VIFType)
	assert.Equal(t, "DOWN", unwired.Status)
	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusConflict), "%v", refused)
	assert.Equal(t, "ACTIVE", removed.Status)
	assert.Equal(t, "DOWN", detached.Status)
	assert.Equal(t, "DOWN", released.Status)
	assert.Equal(t, "sandstack", leftover.HostID)
	assert.Equal(t, "trunk:subport", leftover.DeviceOwner)
	assert.Equal(t, "DOWN", leftover.Status)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/rpc/handlers/l3_rpc.py#L151-L185
func TestNeutronRouterAndFloatingIPPortBindings(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createFloatingIPResources(t, provider)
	ctx := t.Context()
	admin := &gophercloud.ServiceClient{
		ProviderClient: &gophercloud.ProviderClient{TokenID: issueAdminToken(t, instance, "").ID},
		Endpoint:       instance.URL + "/network/", ResourceBase: instance.URL + "/network/v2.0/",
	}
	floating, err := floatingips.Create(ctx, resources.service, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, PortID: resources.portID,
	}).Extract()
	require.NoError(t, err)
	byOwner := func(owner string) boundPort {
		pages, err := ports.List(admin, ports.ListOpts{DeviceOwner: owner}).AllPages(ctx)
		require.NoError(t, err)
		var found []boundPort
		require.NoError(t, ports.ExtractPortsInto(pages, &found))
		require.Len(t, found, 1, owner)
		return found[0]
	}

	gateway := byOwner("network:router_gateway")
	inside := byOwner("network:router_interface")
	address := byOwner("network:floatingip")

	assert.NotEmpty(t, floating.ID)
	for _, port := range []boundPort{gateway, inside} {
		assert.Equal(t, "sandstack", port.HostID)
		assert.Equal(t, "ovs", port.VIFType)
		assert.Equal(t, "ACTIVE", port.Status)
	}
	assert.Empty(t, address.HostID)
	assert.Equal(t, "unbound", address.VIFType)
	assert.Equal(t, "N/A", address.Status)
}
