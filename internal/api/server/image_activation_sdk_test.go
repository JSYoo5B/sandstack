package server_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudDeactivatesAndReactivatesImage(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	clients := newBootClients(t, instance)
	client, err := openstack.NewImageV2(authenticate(t, instance), gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	noContent := &gophercloud.RequestOpts{OkCodes: []int{http.StatusNoContent}}
	action := func(name string) {
		t.Helper()
		_, err := client.Post(ctx, client.ServiceURL("images", fixtureImageID, "actions", name), nil, nil, noContent)
		require.NoError(t, err)
	}
	listByStatus := func(status images.ImageStatus) []images.Image {
		t.Helper()
		pages, err := images.List(client, images.ListOpts{Status: status}).AllPages(ctx)
		require.NoError(t, err)
		found, err := images.ExtractImages(pages)
		require.NoError(t, err)
		return found
	}
	boot := func() error {
		t.Helper()
		_, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
			Name: "from-image", ImageRef: fixtureImageID, FlavorRef: "1",
		}, nil).Extract()
		return err
	}
	_, err = subnets.Create(ctx, clients.network, subnets.CreateOpts{
		NetworkID: fixtureNetworkID, CIDR: "10.20.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	reader, err := imagedata.Download(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)
	baseline, err := io.ReadAll(reader)
	require.NoError(t, reader.Close())
	require.NoError(t, err)

	action("deactivate")
	action("deactivate")
	deactivated, err := images.Get(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)
	_, downloadErr := imagedata.Download(ctx, client, fixtureImageID).Extract()
	bootErr := boot()
	listed := listByStatus(images.ImageStatusDeactivated)

	assert.Equal(t, images.ImageStatusDeactivated, deactivated.Status)
	require.Len(t, listed, 1)
	assert.Equal(t, fixtureImageID, listed[0].ID)
	assert.True(t, gophercloud.ResponseCodeIs(downloadErr, http.StatusForbidden), "%v", downloadErr)
	assert.True(t, gophercloud.ResponseCodeIs(bootErr, http.StatusBadRequest), "%v", bootErr)
	assert.ErrorContains(t, bootErr, "Image "+fixtureImageID+" is not active.")

	action("reactivate")
	action("reactivate")
	reactivated, err := images.Get(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)
	reader, err = imagedata.Download(ctx, client, fixtureImageID).Extract()
	require.NoError(t, err)
	restored, err := io.ReadAll(reader)
	require.NoError(t, reader.Close())
	require.NoError(t, err)

	assert.Equal(t, images.ImageStatusActive, reactivated.Status)
	assert.Empty(t, listByStatus(images.ImageStatusDeactivated))
	assert.Equal(t, baseline, restored)
	assert.NoError(t, boot())
}
