package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/trunks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L2489-L2513
func TestNovaDeleteUnplacedServerWithTrunkParentPortWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	ctx := t.Context()
	status, _, body := request(t, instance, http.MethodPut, "/_sandstack/compute/hold-builds", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "1", ImageRef: fixtureImageID,
		Networks: []servers.Network{{UUID: fixtureNetworkID}},
	}, nil).Extract()
	require.NoError(t, err)
	listed := func(opts ports.ListOpts) []ports.Port {
		pages, err := ports.List(clients.network, opts).AllPages(ctx)
		require.NoError(t, err)
		found, err := ports.ExtractPorts(pages)
		require.NoError(t, err)
		return found
	}
	bound := listed(ports.ListOpts{DeviceID: created.ID})
	require.Len(t, bound, 1)
	_, err = trunks.Create(ctx, clients.network, trunks.CreateOpts{PortID: bound[0].ID}).Extract()
	require.NoError(t, err)

	require.NoError(t, servers.Delete(ctx, clients.compute, created.ID).ExtractErr())

	assert.Empty(t, listed(ports.ListOpts{DeviceID: created.ID}))
	kept, err := ports.Get(ctx, clients.network, bound[0].ID).Extract()
	require.NoError(t, err)
	assert.Empty(t, kept.DeviceOwner)
}
