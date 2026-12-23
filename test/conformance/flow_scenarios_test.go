package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/attachinterfaces"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/secgroups"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type flowServer struct {
	id     string
	volume string
}

func bootFromVolume(
	t *testing.T, env *Env, fixture computeFixture, name string, device servers.BlockDevice,
	network servers.Network,
) flowServer {
	t.Helper()
	client := fixture.client
	device.BootIndex = 0
	device.DestinationType = servers.DestinationVolume
	created, err := servers.Create(env.Ctx(), client, servers.CreateOpts{
		Name:        name,
		FlavorRef:   fixture.flavorID,
		Networks:    []servers.Network{network},
		BlockDevice: []servers.BlockDevice{device},
	}, nil).Extract()
	require.NoError(t, err)
	cleanupServer(env, client, created.ID)
	env.Poll("active server", func(ctx context.Context) error {
		return waitForServer(ctx, client, created.ID, "ACTIVE")
	})
	server, err := servers.Get(env.Ctx(), client, created.ID).Extract()
	require.NoError(t, err)
	require.Len(t, server.AttachedVolumes, 1)
	return flowServer{id: created.ID, volume: server.AttachedVolumes[0].ID}
}

func getVolume(t *testing.T, env *Env, client *gophercloud.ServiceClient, id string) *volumes.Volume {
	t.Helper()
	volume, err := volumes.Get(env.Ctx(), client, id).Extract()
	require.NoError(t, err)
	return volume
}

func expectVolumeStatus(t *testing.T, env *Env, client *gophercloud.ServiceClient, id, status string) {
	t.Helper()
	env.Poll(status+" volume", func(ctx context.Context) error {
		return volumes.WaitForStatus(ctx, client, id, status)
	})
}

func cleanupVolume(env *Env, client *gophercloud.ServiceClient, id string) {
	env.Cleanup("volume "+id, func(ctx context.Context) error {
		return volumes.Delete(ctx, client, id, volumes.DeleteOpts{Cascade: true}).ExtractErr()
	})
}

func flowBootFromVolume(t *testing.T, env *Env) {
	fixture := prepareCompute(t, env)
	compute := fixture.client
	var volumeClient, imageClient, networkClient *gophercloud.ServiceClient
	var externalID, dataID string
	env.Quietly(func() {
		volumeClient = env.Primary().Volume()
		imageClient = env.Primary().Image()
		networkClient = env.Primary().Network()
		externalID = externalNetwork(t, env, networkClient)
		dataID = createAvailableVolume(t, env, volumeClient, volumes.CreateOpts{Name: env.Name("data"), Size: 1}).ID
	})
	env.Alias(externalID, "external-network")
	env.Alias(dataID, "data-volume")
	volumeClient.Microversion = "3.42"

	var portID, floatingID string
	env.Quietly(func() {
		page, err := networks.Get(env.Ctx(), networkClient, fixture.networkID).Extract()
		require.NoError(t, err)
		require.Len(t, page.Subnets, 1)
		router := createRouter(t, env, networkClient, &routers.GatewayInfo{NetworkID: externalID})
		_, err = routers.AddInterface(env.Ctx(), networkClient, router.ID, routers.AddInterfaceOpts{
			SubnetID: page.Subnets[0],
		}).Extract()
		require.NoError(t, err)
		env.Cleanup("router interface", func(ctx context.Context) error {
			return routers.RemoveInterface(ctx, networkClient, router.ID, routers.RemoveInterfaceOpts{
				SubnetID: page.Subnets[0],
			}).Err
		})
		portID = createPort(t, env, networkClient, fixture.networkID, "port").ID
	})
	env.Alias(portID, "port")

	image := servers.BlockDevice{SourceType: servers.SourceImage, UUID: fixture.imageID, VolumeSize: 1}
	ephemeral := image
	ephemeral.DeleteOnTermination = true
	disposable := bootFromVolume(t, env, fixture, env.Name("disposable"), ephemeral,
		servers.Network{UUID: fixture.networkID})
	kept := bootFromVolume(t, env, fixture, env.Name("kept"), image, servers.Network{Port: portID})
	env.Alias(disposable.volume, "disposable-root")
	env.Alias(kept.volume, "kept-root")
	cleanupVolume(env, volumeClient, kept.volume)

	root := getVolume(t, env, volumeClient, kept.volume)
	assert.Equal(t, "in-use", root.Status)
	assert.Equal(t, "true", root.Bootable)
	assert.Equal(t, fixture.imageID, root.VolumeImageMetadata["image_id"])
	require.Len(t, root.Attachments, 1)
	assert.Equal(t, kept.id, root.Attachments[0].ServerID)

	floating, err := floatingips.Create(env.Ctx(), networkClient, floatingips.CreateOpts{
		FloatingNetworkID: externalID, PortID: portID,
	}).Extract()
	require.NoError(t, err)
	floatingID = floating.ID
	env.Cleanup("floating IP "+floatingID, func(ctx context.Context) error {
		return floatingips.Delete(ctx, networkClient, floatingID).ExtractErr()
	})

	_, err = volumeattach.Create(env.Ctx(), compute, kept.id, volumeattach.CreateOpts{VolumeID: dataID}).Extract()
	require.NoError(t, err)
	expectVolumeStatus(t, env, volumeClient, dataID, "in-use")
	require.NoError(t, volumes.ExtendSize(env.Ctx(), volumeClient, dataID, volumes.ExtendSizeOpts{NewSize: 2}).ExtractErr())
	assert.Equal(t, "extending", getVolume(t, env, volumeClient, dataID).Status)
	env.Complete(VolumeExtend, dataID)
	expectVolumeStatus(t, env, volumeClient, dataID, "in-use")
	assert.Equal(t, 2, getVolume(t, env, volumeClient, dataID).Size)
	assertStatusCode(t, volumes.Delete(env.Ctx(), volumeClient, dataID, nil).ExtractErr(), http.StatusBadRequest)
	require.NoError(t, volumeattach.Delete(env.Ctx(), compute, kept.id, dataID).ExtractErr())
	expectVolumeStatus(t, env, volumeClient, dataID, "available")
	assertStatusCode(t, volumeattach.Delete(env.Ctx(), compute, kept.id, kept.volume).ExtractErr(), http.StatusBadRequest)

	imageID, err := servers.CreateImage(env.Ctx(), compute, kept.id, servers.CreateImageOpts{
		Name: env.Name("server-snapshot"),
	}).ExtractImageID()
	require.NoError(t, err)
	env.Alias(imageID, "server-snapshot-image")
	env.Cleanup("image "+imageID, func(ctx context.Context) error {
		return images.Delete(ctx, imageClient, imageID).ExtractErr()
	})
	pages, err := snapshots.List(volumeClient, snapshots.ListOpts{VolumeID: kept.volume}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := snapshots.ExtractSnapshots(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	snapshotID := listed[0].ID
	env.Alias(snapshotID, "root-snapshot")
	env.Cleanup("snapshot "+snapshotID, func(ctx context.Context) error {
		err := snapshots.Delete(ctx, volumeClient, snapshotID).ExtractErr()
		if err != nil {
			return err
		}
		return waitUntilGone(ctx, func(ctx context.Context) error {
			return snapshots.Get(ctx, volumeClient, snapshotID).Err
		})
	})
	env.Complete(SnapshotCreate, snapshotID)
	env.Poll("available snapshot", func(ctx context.Context) error {
		return snapshots.WaitForStatus(ctx, volumeClient, snapshotID, "available")
	})
	snapshotImage, err := images.Get(env.Ctx(), imageClient, imageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, images.ImageStatusActive, snapshotImage.Status)

	fromImage, err := servers.Create(env.Ctx(), compute, servers.CreateOpts{
		Name: env.Name("from-image"), ImageRef: imageID, FlavorRef: fixture.flavorID,
		Networks: []servers.Network{{UUID: fixture.networkID}},
	}, nil).Extract()
	require.NoError(t, err)
	cleanupServer(env, compute, fromImage.ID)
	restored := expectServerStatus(t, env, compute, fromImage.ID, "ACTIVE")
	require.Len(t, restored.AttachedVolumes, 1)
	restoredRoot := restored.AttachedVolumes[0].ID
	env.Alias(restoredRoot, "restored-root")
	cleanupVolume(env, volumeClient, restoredRoot)

	fromSnapshot := bootFromVolume(t, env, fixture, env.Name("from-snapshot"), servers.BlockDevice{
		SourceType: servers.SourceSnapshot, UUID: snapshotID, DeleteOnTermination: true,
	}, servers.Network{UUID: fixture.networkID})
	env.Alias(fromSnapshot.volume, "snapshot-root")
	require.NoError(t, snapshots.Delete(env.Ctx(), volumeClient, snapshotID).ExtractErr())
	env.PollUntilGone("deleted snapshot", func(ctx context.Context) error {
		return snapshots.Get(ctx, volumeClient, snapshotID).Err
	})

	_, err = snapshots.Create(env.Ctx(), volumeClient, snapshots.CreateOpts{VolumeID: disposable.volume}).Extract()
	assertStatusCode(t, err, http.StatusBadRequest)
	pinned, err := snapshots.Create(env.Ctx(), volumeClient, snapshots.CreateOpts{
		VolumeID: disposable.volume, Force: true,
	}).Extract()
	require.NoError(t, err)
	env.Alias(pinned.ID, "pinned-snapshot")
	cleanupVolume(env, volumeClient, disposable.volume)
	env.Complete(SnapshotCreate, pinned.ID)

	deleteServer(t, env, compute, fromSnapshot.id)
	deleteServer(t, env, compute, fromImage.ID)
	deleteServer(t, env, compute, disposable.id)
	deleteServer(t, env, compute, kept.id)
	for _, id := range []string{fromSnapshot.volume} {
		env.PollUntilGone("volume deleted with its server", func(ctx context.Context) error {
			return volumes.Get(ctx, volumeClient, id).Err
		})
	}
	expectVolumeStatus(t, env, volumeClient, kept.volume, "available")
	expectVolumeStatus(t, env, volumeClient, restoredRoot, "available")
	expectVolumeStatus(t, env, volumeClient, disposable.volume, "available")
	assert.Empty(t, getVolume(t, env, volumeClient, disposable.volume).Attachments)
	owned, err := ports.List(networkClient, ports.ListOpts{DeviceID: disposable.id}).AllPages(env.Ctx())
	require.NoError(t, err)
	leftover, err := ports.ExtractPorts(owned)
	require.NoError(t, err)
	assert.Empty(t, leftover)

	port, err := ports.Get(env.Ctx(), networkClient, portID).Extract()
	require.NoError(t, err)
	assert.Empty(t, port.DeviceID)
	assert.Empty(t, port.DeviceOwner)
	remaining, err := floatingips.Get(env.Ctx(), networkClient, floatingID).Extract()
	require.NoError(t, err)
	assert.Equal(t, portID, remaining.PortID)
}

func flowNetworkLife(t *testing.T, env *Env) {
	fixture := prepareCompute(t, env)
	compute := fixture.client
	var client *gophercloud.ServiceClient
	var externalID string
	env.Quietly(func() {
		client = env.Primary().Network()
		externalID = externalNetwork(t, env, client)
	})
	env.Alias(externalID, "external-network")
	network, subnet := createNetworkWithSubnet(t, env, client)
	router := createRouter(t, env, client, &routers.GatewayInfo{NetworkID: externalID})
	added, err := routers.AddInterface(env.Ctx(), client, router.ID, routers.AddInterfaceOpts{
		SubnetID: subnet.ID,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("router interface", func(ctx context.Context) error {
		return routers.RemoveInterface(ctx, client, router.ID, routers.RemoveInterfaceOpts{
			SubnetID: subnet.ID,
		}).Err
	})

	var first, second *groups.SecGroup
	env.Quietly(func() {
		first = createSecurityGroup(t, env, client, "first")
		second = createSecurityGroup(t, env, client, "second")
	})
	port := createPortWith(t, env, client, ports.CreateOpts{
		NetworkID: network.ID, SecurityGroups: &[]string{first.ID},
	}, "port")

	server, err := servers.Create(env.Ctx(), compute, servers.CreateOpts{
		Name: env.Name("server"), ImageRef: fixture.imageID, FlavorRef: fixture.flavorID,
		Networks: []servers.Network{{Port: port.ID}},
	}, nil).Extract()
	require.NoError(t, err)
	cleanupServer(env, compute, server.ID)
	expectServerStatus(t, env, compute, server.ID, "ACTIVE")
	floating, err := floatingips.Create(env.Ctx(), client, floatingips.CreateOpts{
		FloatingNetworkID: externalID, PortID: port.ID,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("floating IP "+floating.ID, func(ctx context.Context) error {
		return floatingips.Delete(ctx, client, floating.ID).ExtractErr()
	})
	addressed, err := servers.Get(env.Ctx(), compute, server.ID).Extract()
	require.NoError(t, err)
	assert.Len(t, addressed.Addresses, 1)

	_, err = ports.Update(env.Ctx(), client, port.ID, ports.UpdateOpts{
		SecurityGroups: &[]string{second.ID},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{second.Name}, serverSecurityGroupNames(t, env, compute, server.ID))
	require.NoError(t, secgroups.AddServer(env.Ctx(), compute, server.ID, first.Name).ExtractErr())
	changed, err := ports.Get(env.Ctx(), client, port.ID).Extract()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{first.ID, second.ID}, changed.SecurityGroups)
	require.NoError(t, secgroups.RemoveServer(env.Ctx(), compute, server.ID, second.Name).ExtractErr())
	shown, err := servers.Get(env.Ctx(), compute, server.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, []map[string]any{{"name": first.Name}}, shown.SecurityGroups)

	conflict := func(err error) {
		t.Helper()
		assertStatusCode(t, err, http.StatusConflict)
	}
	conflict(groups.Delete(env.Ctx(), client, first.ID).ExtractErr())
	conflict(ports.Delete(env.Ctx(), client, added.PortID).ExtractErr())
	conflict(routers.Delete(env.Ctx(), client, router.ID).ExtractErr())
	conflict(subnets.Delete(env.Ctx(), client, subnet.ID).ExtractErr())
	_, err = routers.RemoveInterface(env.Ctx(), client, router.ID, routers.RemoveInterfaceOpts{
		SubnetID: subnet.ID,
	}).Extract()
	conflict(err)
	_, err = routers.Update(env.Ctx(), client, router.ID, routers.UpdateOpts{
		GatewayInfo: &routers.GatewayInfo{},
	}).Extract()
	conflict(err)

	require.NoError(t, floatingips.Delete(env.Ctx(), client, floating.ID).ExtractErr())
	assertStatusCode(t, ports.Delete(env.Ctx(), client, port.ID).ExtractErr(), http.StatusForbidden)
	require.NoError(t, attachinterfaces.Delete(env.Ctx(), compute, server.ID, port.ID).ExtractErr())
	env.Poll("server without the port", func(ctx context.Context) error {
		return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
			current, err := servers.Get(ctx, compute, server.ID).Extract()
			if err != nil {
				return false, err
			}
			return len(current.Addresses) == 0, nil
		})
	})
	bare, err := servers.Get(env.Ctx(), compute, server.ID).Extract()
	require.NoError(t, err)
	assert.Empty(t, bare.SecurityGroups)
	assert.Empty(t, serverSecurityGroupNames(t, env, compute, server.ID))
	err = ports.Get(env.Ctx(), client, port.ID).Err
	require.NoError(t, err)
	require.NoError(t, ports.Delete(env.Ctx(), client, port.ID).ExtractErr())
	deleteServer(t, env, compute, server.ID)

	require.NoError(t, groups.Delete(env.Ctx(), client, first.ID).ExtractErr())
	require.NoError(t, groups.Delete(env.Ctx(), client, second.ID).ExtractErr())
	conflict(networks.Delete(env.Ctx(), client, network.ID).ExtractErr())
	_, err = routers.RemoveInterface(env.Ctx(), client, router.ID, routers.RemoveInterfaceOpts{
		SubnetID: subnet.ID,
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, routers.Delete(env.Ctx(), client, router.ID).ExtractErr())
	require.NoError(t, subnets.Delete(env.Ctx(), client, subnet.ID).ExtractErr())
	require.NoError(t, networks.Delete(env.Ctx(), client, network.ID).ExtractErr())
	err = ports.Get(env.Ctx(), client, added.PortID).Err
	assertStatusCode(t, err, http.StatusNotFound)

	pages, err := groups.List(client, groups.ListOpts{Name: "default", ProjectID: env.Primary().ProjectID()}).AllPages(env.Ctx())
	require.NoError(t, err)
	defaults, err := groups.ExtractGroups(pages)
	require.NoError(t, err)
	require.Len(t, defaults, 1)
	conflict(groups.Delete(env.Ctx(), client, defaults[0].ID).ExtractErr())
}

func createSecurityGroup(t *testing.T, env *Env, client *gophercloud.ServiceClient, suffix string) *groups.SecGroup {
	t.Helper()
	group, err := groups.Create(env.Ctx(), client, groups.CreateOpts{Name: env.Name(suffix)}).Extract()
	require.NoError(t, err)
	env.Cleanup("security group "+group.ID, func(ctx context.Context) error {
		return groups.Delete(ctx, client, group.ID).ExtractErr()
	})
	return group
}
