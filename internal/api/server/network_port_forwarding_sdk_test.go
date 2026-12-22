package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/portforwarding"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/layer3/portforwarding/requests.go
func TestGophercloudManagesPortForwardings(t *testing.T) {
	instance := startServer(t, "")
	resources := createFloatingIPResources(t, authenticate(t, instance))
	client := resources.service
	ctx := t.Context()
	floating, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID,
	}).Extract()
	require.NoError(t, err)

	first, err := portforwarding.Create(ctx, client, floating.ID, portforwarding.CreateOpts{
		ExternalPort: 2222, InternalPort: 22, Protocol: "tcp",
		InternalPortID: resources.portID, InternalIPAddress: resources.fixedIP, Description: "ssh",
	}).Extract()
	require.NoError(t, err)
	_, err = portforwarding.Create(ctx, client, floating.ID, portforwarding.CreateOpts{
		ExternalPort: 8080, InternalPort: 80, Protocol: "udp",
		InternalPortID: resources.portID, InternalIPAddress: resources.fixedIP,
	}).Extract()
	require.NoError(t, err)
	forwarded, err := floatingips.Get(ctx, client, floating.ID).Extract()
	require.NoError(t, err)
	updated, err := portforwarding.Update(ctx, client, floating.ID, first.ID, portforwarding.UpdateOpts{
		ExternalPort: 2200,
	}).Extract()
	require.NoError(t, err)
	shown, err := portforwarding.Get(ctx, client, floating.ID, first.ID).Extract()
	require.NoError(t, err)
	pages, err := portforwarding.List(client, portforwarding.ListOpts{
		SortKey: "protocol", SortDir: "desc",
	}, floating.ID).AllPages(ctx)
	require.NoError(t, err)
	listed, err := portforwarding.ExtractPortForwardings(pages)
	require.NoError(t, err)
	refused := floatingips.Delete(ctx, client, floating.ID).ExtractErr()
	for _, forwarding := range listed {
		require.NoError(t, portforwarding.Delete(ctx, client, floating.ID, forwarding.ID).ExtractErr())
	}
	released, err := floatingips.Get(ctx, client, floating.ID).Extract()
	require.NoError(t, err)
	_, missing := portforwarding.Get(ctx, client, floating.ID, first.ID).Extract()

	assert.Equal(t, resources.routerID, forwarded.RouterID)
	assert.Equal(t, "ACTIVE", forwarded.Status)
	assert.Equal(t, 2200, updated.ExternalPort)
	assert.Equal(t, updated, shown)
	assert.Equal(t, "ssh", shown.Description)
	require.Len(t, listed, 2)
	assert.Equal(t, "udp", listed[0].Protocol)
	assert.Equal(t, first.ID, listed[1].ID)
	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusConflict), "%v", refused)
	assert.Empty(t, released.RouterID)
	assert.Equal(t, "DOWN", released.Status)
	assert.True(t, gophercloud.ResponseCodeIs(missing, http.StatusNotFound), "%v", missing)
}
