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
	require.NoError(t, servers.Delete(ctx, clients.compute, server.ID).ExtractErr())
	released := show()
	require.NoError(t, trunks.Delete(ctx, client, trunk.ID).ExtractErr())

	assert.Equal(t, "unbound", unbound.VIFType)
	assert.Empty(t, unbound.HostID)
	assert.Equal(t, "normal", unbound.VNICType)
	assert.Equal(t, "sandstack", bound.HostID)
	assert.Equal(t, "ovs", bound.VIFType)
	assert.Equal(t, map[string]any{
		"port_filter": true, "connectivity": "l2", "ovs_create_tap": true,
		"bridge_name": "br-int", "datapath_type": "system", "bound_drivers": map[string]any{"0": "ovn"},
	}, bound.VIFDetails)
	assert.Equal(t, portsbinding.PortsBindingExt{VNICType: "normal"}, asMember.PortsBindingExt)
	assert.Equal(t, "ACTIVE", active.Status)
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
	assert.JSONEq(t, neutronErrorBody("HTTPBadRequest",
		"Invalid input for binding:vnic_type. Reason: wrong is not in valid_values."), string(vnicBody))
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

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/trunk/drivers/ovn/trunk_driver.py
func TestTrunkOnABoundParentFollowsTheOVNDriver(t *testing.T) {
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
	ids := createTrunkPorts(t, client, 3)
	subPort := func(index int) trunks.Subport {
		return trunks.Subport{PortID: ids[index], SegmentationType: "vlan", SegmentationID: 100 + index}
	}
	show := func(index int) boundPort {
		var port boundPort
		require.NoError(t, ports.Get(ctx, admin, ids[index]).ExtractInto(&port))
		return port
	}
	get := func(id string) *trunks.Trunk {
		trunk, err := trunks.Get(ctx, client, id).Extract()
		require.NoError(t, err)
		return trunk
	}
	server, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "trunked", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{Port: ids[0]}},
	}, nil).Extract()
	require.NoError(t, err)

	trunk, err := trunks.Create(ctx, client, trunks.CreateOpts{
		PortID: ids[0], Subports: []trunks.Subport{subPort(1)},
	}).Extract()
	require.NoError(t, err)
	created := show(1)
	added, err := trunks.AddSubports(ctx, client, trunk.ID, trunks.AddSubportsOpts{
		Subports: []trunks.Subport{subPort(2)},
	}).Extract()
	require.NoError(t, err)
	afterAdd, hotAdded := get(trunk.ID), show(2)
	removed, err := trunks.RemoveSubports(ctx, client, trunk.ID, trunks.RemoveSubportsOpts{
		Subports: []trunks.RemoveSubport{{PortID: ids[2]}},
	}).Extract()
	require.NoError(t, err)
	afterRemove, detached := get(trunk.ID), show(2)
	require.NoError(t, servers.Delete(ctx, clients.compute, server.ID).ExtractErr())
	released, leftover := get(trunk.ID), show(1)
	require.NoError(t, trunks.Delete(ctx, client, trunk.ID).ExtractErr())
	cleared := show(1)

	assert.Equal(t, "ACTIVE", trunk.Status)
	assert.Equal(t, "trunk:subport", created.DeviceOwner)
	assert.Empty(t, created.DeviceID)
	assert.Empty(t, created.HostID)
	assert.Equal(t, "ovs", created.VIFType)
	assert.Empty(t, created.VIFDetails)
	assert.Equal(t, map[string]any{"parent_name": ids[0], "tag": float64(101)}, created.Profile)
	assert.Equal(t, "ACTIVE", created.Status)
	assert.Equal(t, "DOWN", added.Status)
	assert.Equal(t, "ACTIVE", afterAdd.Status)
	assert.Equal(t, "ACTIVE", hotAdded.Status)
	assert.Equal(t, "DOWN", removed.Status)
	assert.Equal(t, "ACTIVE", afterRemove.Status)
	assert.Empty(t, detached.DeviceOwner)
	assert.Empty(t, detached.Profile)
	assert.Equal(t, "unbound", detached.VIFType)
	assert.Equal(t, "DOWN", detached.Status)
	assert.Equal(t, "DOWN", released.Status)
	assert.Equal(t, "trunk:subport", leftover.DeviceOwner)
	assert.Equal(t, "DOWN", leftover.Status)
	assert.Empty(t, cleared.DeviceOwner)
	assert.Equal(t, "unbound", cleared.VIFType)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/drivers/ovn/mech_driver/mech_driver.py#L1555-L1570
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/services/ovn_l3/plugin.py#L320-L336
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
	assert.Equal(t, "sandstack", gateway.HostID)
	assert.Equal(t, "ovs", gateway.VIFType)
	assert.Equal(t, "ACTIVE", gateway.Status)
	assert.Empty(t, inside.HostID)
	assert.Equal(t, "unbound", inside.VIFType)
	assert.Equal(t, "ACTIVE", inside.Status)
	assert.Empty(t, address.HostID)
	assert.Equal(t, "unbound", address.VIFType)
	assert.Equal(t, "N/A", address.Status)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L1968-L1990
func TestNeutronKeepsVNICTypeOfBoundPort(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	portID := createTrunkPorts(t, client, 1)[0]
	update := func(body string) (int, string) {
		status, _, response := request(t, instance, http.MethodPut, "/network/v2.0/ports/"+portID,
			`{"port":{`+body+`}}`, auth)
		return status, string(response)
	}

	unbound, _ := update(`"binding:vnic_type":"direct"`)
	bound, _ := update(`"binding:vnic_type":"normal","binding:host_id":"sandstack"`)
	same, _ := update(`"binding:vnic_type":"normal"`)
	changed, refusal := update(`"binding:vnic_type":"direct","binding:host_id":""`)
	failed, _ := update(`"binding:host_id":"unknown-host"`)
	changedAfterFailure, _ := update(`"binding:vnic_type":"direct"`)

	assert.Equal(t, http.StatusOK, unbound)
	assert.Equal(t, http.StatusOK, bound)
	assert.Equal(t, http.StatusOK, same)
	assert.Equal(t, http.StatusConflict, changed)
	assert.Contains(t, refusal, `"type":"PortInUse"`)
	assert.Contains(t, refusal, "Unable to complete operation on port "+portID+" for network "+fixtureNetworkID)
	assert.Equal(t, http.StatusOK, failed)
	assert.Equal(t, http.StatusConflict, changedAfterFailure)
}
