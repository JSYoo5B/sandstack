package server_test

import (
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/models/l3.py#L109-L113
func TestGophercloudMovesFloatingIPOntoUsedFixedAddress(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	client, ctx := resources.service, t.Context()
	port, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: resources.networkID,
		FixedIPs:  []ports.IP{{SubnetID: resources.subnetID}, {SubnetID: resources.subnetID}},
	}).Extract()
	require.NoError(t, err)
	require.Len(t, port.FixedIPs, 2)
	create := func(address string) *floatingips.FloatingIP {
		t.Helper()
		created, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
			FloatingNetworkID: resources.externalNetworkID, PortID: port.ID, FixedIP: address,
		}).Extract()
		require.NoError(t, err)
		return created
	}
	create(port.FixedIPs[0].IPAddress)
	second := create(port.FixedIPs[1].IPAddress)

	_, refused := floatingips.Update(ctx, client, second.ID, floatingips.UpdateOpts{
		PortID: &port.ID, FixedIP: port.FixedIPs[0].IPAddress,
	}).Extract()
	read, err := floatingips.Get(ctx, client, second.ID).Extract()
	require.NoError(t, err)

	require.Error(t, refused)
	assert.Contains(t, refused.Error(), "NeutronDbObjectDuplicateEntry")
	assert.Contains(t, refused.Error(), resources.externalNetworkID+"-"+port.ID+"-"+port.FixedIPs[0].IPAddress)
	assert.Equal(t, port.FixedIPs[1].IPAddress, read.FixedIP)
}
