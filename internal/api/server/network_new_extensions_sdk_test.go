package server_test

import (
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/vlantransparent"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMultipleExternalGatewaysSDK(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, authenticate(t, instance).Token())
	ctx := t.Context()
	router, err := routers.Create(ctx, client, routers.CreateOpts{}).Extract()
	require.NoError(t, err)
	gateways := []routers.GatewayInfo{{NetworkID: externalNetworkID}, {NetworkID: externalNetworkID}}
	count := func(result routers.UpdateResult) int {
		var body struct {
			Router struct {
				ExternalGateways []routers.GatewayInfo `json:"external_gateways"`
			} `json:"router"`
		}
		require.NoError(t, result.ExtractInto(&body))
		return len(body.Router.ExternalGateways)
	}

	added := count(routers.AddExternalGateways(ctx, client, router.ID,
		routers.AddExternalGatewaysOpts{ExternalGateways: gateways}))
	cleared := count(routers.UpdateExternalGateways(ctx, client, router.ID,
		routers.UpdateExternalGatewaysOpts{ExternalGateways: []routers.GatewayInfo{}}))
	single := count(routers.AddExternalGateways(ctx, client, router.ID,
		routers.AddExternalGatewaysOpts{ExternalGateways: gateways[:1]}))
	removed := count(routers.RemoveExternalGateways(ctx, client, router.ID,
		routers.RemoveExternalGatewaysOpts{ExternalGateways: gateways[:1]}))

	assert.Equal(t, 2, added)
	assert.Zero(t, cleared)
	assert.Equal(t, 1, single)
	assert.Zero(t, removed)
}

func TestNetworkVLANTransparentSDK(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, authenticate(t, instance).Token())
	ctx := t.Context()
	enabled := true
	type transparentNetwork struct {
		networks.Network
		vlantransparent.TransparentExt
	}

	var created transparentNetwork
	err := networks.Create(ctx, client, vlantransparent.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "trunked"}, VLANTransparent: &enabled,
	}).ExtractInto(&created)
	require.NoError(t, err)
	pages, err := networks.List(client, vlantransparent.ListOptsExt{
		ListOptsBuilder: networks.ListOpts{}, VLANTransparent: &enabled,
	}).AllPages(ctx)
	require.NoError(t, err)
	var listed []transparentNetwork
	require.NoError(t, networks.ExtractNetworksInto(pages, &listed))

	assert.True(t, created.VLANTransparent)
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)
}
