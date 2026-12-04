package conformance

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func computeServerLifecycle(t *testing.T, env *Env) {
	primary := env.Primary()
	client := primary.Compute()
	var flavorID, imageID, networkID string
	env.Quietly(func() {
		flavorID = smallestFlavor(t, env, client)
		imageID = uploadedImage(t, env, primary.Image())
		network, _ := createNetworkWithSubnet(t, env, primary.Network())
		networkID = network.ID
	})
	env.Alias(flavorID, "flavor")
	env.Alias(imageID, "image")
	env.Alias(networkID, "network")
	name := env.Name("server")

	created, err := servers.Create(env.Ctx(), client, servers.CreateOpts{
		Name:      name,
		ImageRef:  imageID,
		FlavorRef: flavorID,
		Networks:  []servers.Network{{UUID: networkID}},
	}, nil).Extract()
	require.NoError(t, err)
	env.Cleanup("server "+created.ID, func(ctx context.Context) error {
		if err := servers.Delete(ctx, client, created.ID).ExtractErr(); err != nil {
			return err
		}
		return waitUntilGone(ctx, func(ctx context.Context) error {
			return servers.Get(ctx, client, created.ID).Err
		})
	})
	env.Poll("active server", func(ctx context.Context) error {
		return waitForServer(ctx, client, created.ID, "ACTIVE")
	})
	fetched, err := servers.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, name, fetched.Name)
	assert.Equal(t, "ACTIVE", fetched.Status)
	assert.Equal(t, flavorID, fetched.Flavor["id"])
	assert.Contains(t, fetched.Addresses, env.Name("network"))

	pages, err := servers.List(client, servers.ListOpts{Name: "^" + name + "$"}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := servers.ExtractServers(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)

	require.NoError(t, servers.Delete(env.Ctx(), client, created.ID).ExtractErr())
	env.PollUntilGone("deleted server", func(ctx context.Context) error {
		return servers.Get(ctx, client, created.ID).Err
	})
}

func waitForServer(ctx context.Context, client *gophercloud.ServiceClient, id, status string) error {
	return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
		server, err := servers.Get(ctx, client, id).Extract()
		if err != nil {
			return false, err
		}
		if server.Status == "ERROR" && status != "ERROR" {
			return false, fmt.Errorf("server %s entered ERROR: %s", id, server.Fault.Message)
		}
		return server.Status == status, nil
	})
}

func smallestFlavor(t *testing.T, env *Env, client *gophercloud.ServiceClient) string {
	t.Helper()
	pages, err := flavors.ListDetail(client, nil).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := flavors.ExtractFlavors(pages)
	require.NoError(t, err)
	require.NotEmpty(t, listed)

	smallest := listed[0]
	for _, flavor := range listed[1:] {
		if flavor.RAM < smallest.RAM || (flavor.RAM == smallest.RAM && flavor.Disk < smallest.Disk) {
			smallest = flavor
		}
	}
	return smallest.ID
}

func uploadedImage(t *testing.T, env *Env, client *gophercloud.ServiceClient) string {
	t.Helper()
	payload := imagePayload(t)
	image, err := images.Create(env.Ctx(), client, images.CreateOpts{
		Name:            env.Name("image"),
		ContainerFormat: "bare",
		DiskFormat:      "qcow2",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("image "+image.ID, func(ctx context.Context) error {
		return images.Delete(ctx, client, image.ID).ExtractErr()
	})

	err = imagedata.Upload(env.Ctx(), client, image.ID, bytes.NewReader(payload)).ExtractErr()
	require.NoError(t, err)
	require.NoError(t, waitForImage(env.Ctx(), client, image.ID))
	return image.ID
}
