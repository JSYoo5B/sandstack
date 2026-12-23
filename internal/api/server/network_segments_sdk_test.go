package server_test

import (
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/portsbinding"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/provider"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/segments"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/extensions/segments/requests.go
func TestGophercloudManagesSegments(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	network, err := networks.Create(ctx, client, networks.CreateOpts{Name: "segmented"}).Extract()
	require.NoError(t, err)

	created, err := segments.Create(ctx, client, segments.CreateOpts{
		NetworkID: network.ID, NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 9, Name: "a",
	}).Extract()
	require.NoError(t, err)
	name := "b"
	updated, err := segments.Update(ctx, client, created.ID, segments.UpdateOpts{Name: &name}).Extract()
	require.NoError(t, err)
	shown, err := segments.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	pages, err := segments.List(client, segments.ListOpts{NetworkID: network.ID, NetworkType: "vlan"}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := segments.ExtractSegments(pages)
	require.NoError(t, err)
	require.NoError(t, segments.Delete(ctx, client, created.ID).ExtractErr())

	assert.Equal(t, "b", updated.Name)
	assert.Equal(t, updated, shown)
	require.Len(t, listed, 1)
	assert.Equal(t, 9, listed[0].SegmentationID)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/subnets/requests.go
func TestGophercloudAssociatesSubnetsWithSegments(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	network, err := networks.Create(ctx, client, networks.CreateOpts{}).Extract()
	require.NoError(t, err)
	pages, err := segments.List(client, segments.ListOpts{NetworkID: network.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := segments.ExtractSegments(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)

	created, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, IPVersion: gophercloud.IPv4, CIDR: "10.5.0.0/24", SegmentID: listed[0].ID,
	}).Extract()
	require.NoError(t, err)
	subnetPages, err := subnets.List(client, subnets.ListOpts{SegmentID: listed[0].ID}).AllPages(ctx)
	require.NoError(t, err)
	found, err := subnets.ExtractSubnets(subnetPages)
	require.NoError(t, err)

	assert.Equal(t, listed[0].ID, created.SegmentID)
	require.Len(t, found, 1)
	assert.Equal(t, created.ID, found[0].ID)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/networking/v2/ports/requests.go
func TestGophercloudBindsDeferredPorts(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	network, err := networks.Create(ctx, client, provider.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{},
		Segments:          []provider.Segment{{NetworkType: "vlan", PhysicalNetwork: "public", SegmentationID: 11}},
	}).Extract()
	require.NoError(t, err)
	pages, err := segments.List(client, segments.ListOpts{NetworkID: network.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := segments.ExtractSegments(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	_, err = subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, IPVersion: gophercloud.IPv4, CIDR: "10.6.0.0/24", SegmentID: listed[0].ID,
	}).Extract()
	require.NoError(t, err)
	created, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: network.ID}).Extract()
	require.NoError(t, err)

	host := "sandstack"
	updated, err := ports.Update(ctx, client, created.ID, portsbinding.UpdateOptsExt{
		UpdateOptsBuilder: ports.UpdateOpts{}, HostID: &host,
	}).Extract()
	require.NoError(t, err)

	assert.Empty(t, created.FixedIPs)
	assert.Len(t, updated.FixedIPs, 1)
}
