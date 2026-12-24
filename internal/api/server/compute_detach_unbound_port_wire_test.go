package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L629-L698
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L1968-L1971
func TestNovaDetachLeavesDeviceOnPortWithoutActiveBindingWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	resources := createFloatingIPResources(t, authenticate(t, f.instance))
	clients := newBootClients(t, f.instance)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{Port: resources.portID}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	port := portsPath + "/" + resources.portID
	status, data := f.send(t, http.MethodDelete, port+"/bindings/sandstack", "", f.service)
	require.Equal(t, http.StatusNoContent, status, data)
	before := f.attributes(t, port)
	require.Equal(t, created.ID, before["device_id"])

	status, data = f.send(t, http.MethodDelete,
		computePath+"/servers/"+created.ID+"/os-interface/"+resources.portID, "", f.member)

	require.Equal(t, http.StatusAccepted, status, data)
	assert.Equal(t, before, f.attributes(t, port))
}
