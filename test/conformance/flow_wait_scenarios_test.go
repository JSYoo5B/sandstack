package conformance

import (
	"bytes"
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/keypairs"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func flowWaitAndRepeat(t *testing.T, env *Env) {
	env.RequireControl()
	fixture := prepareCompute(t, env)
	compute := fixture.client
	primary := env.Primary()
	volume := primary.Volume()
	image := primary.Image()
	network := primary.Network()
	ctx := env.Ctx()
	volume.Microversion = "3.42"
	status := func(err error, code int) {
		t.Helper()
		assertStatusCode(t, err, code)
	}
	repeat := func(remove func() error) {
		t.Helper()
		require.NoError(t, remove())
		status(remove(), http.StatusNotFound)
	}

	data, err := volumes.Create(ctx, volume, volumes.CreateOpts{
		Name: env.Name("volume"), Size: 1, ImageID: fixture.imageID,
	}, nil).Extract()
	require.NoError(t, err)
	cleanupVolume(env, volume, data.ID)
	assert.Equal(t, "creating", data.Status)
	status(volumes.Delete(ctx, volume, data.ID, nil).ExtractErr(), http.StatusBadRequest)
	_, err = snapshots.Create(ctx, volume, snapshots.CreateOpts{VolumeID: data.ID}).Extract()
	status(err, http.StatusBadRequest)
	env.Complete(VolumeCreate, data.ID)
	expectVolumeStatus(t, env, volume, data.ID, "available")

	snapshot, err := snapshots.Create(ctx, volume, snapshots.CreateOpts{VolumeID: data.ID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "creating", snapshot.Status)
	status(snapshots.Delete(ctx, volume, snapshot.ID).ExtractErr(), http.StatusBadRequest)
	env.Complete(SnapshotCreate, snapshot.ID)
	env.Poll("available snapshot", func(ctx context.Context) error {
		return snapshots.WaitForStatus(ctx, volume, snapshot.ID, "available")
	})
	status(volumes.Delete(ctx, volume, data.ID, nil).ExtractErr(), http.StatusBadRequest)
	require.NoError(t, snapshots.Delete(ctx, volume, snapshot.ID).ExtractErr())
	env.PollUntilGone("deleted snapshot", func(ctx context.Context) error {
		return snapshots.Get(ctx, volume, snapshot.ID).Err
	})
	status(snapshots.Delete(ctx, volume, snapshot.ID).ExtractErr(), http.StatusNotFound)

	extend := volumes.ExtendSizeOpts{NewSize: 2}
	require.NoError(t, volumes.ExtendSize(ctx, volume, data.ID, extend).ExtractErr())
	status(volumes.ExtendSize(ctx, volume, data.ID, volumes.ExtendSizeOpts{NewSize: 3}).ExtractErr(),
		http.StatusBadRequest)
	status(volumes.Delete(ctx, volume, data.ID, nil).ExtractErr(), http.StatusBadRequest)
	env.Complete(VolumeExtend, data.ID)
	expectVolumeStatus(t, env, volume, data.ID, "available")

	queued, err := images.Create(ctx, image, images.CreateOpts{
		Name: env.Name("image"), ContainerFormat: "bare", DiskFormat: "qcow2",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("image "+queued.ID, func(ctx context.Context) error {
		return images.Delete(ctx, image, queued.ID).ExtractErr()
	})
	assert.Equal(t, images.ImageStatusQueued, queued.Status)
	upload := func() error {
		return imagedata.Upload(ctx, image, queued.ID, bytes.NewReader(imagePayload(t))).ExtractErr()
	}
	require.NoError(t, upload())
	require.NoError(t, waitForImage(ctx, image, queued.ID))
	status(upload(), http.StatusConflict)
	repeat(func() error { return images.Delete(ctx, image, queued.ID).ExtractErr() })
	status(images.Get(ctx, image, queued.ID).Err, http.StatusNotFound)

	keys := keypairs.CreateOpts{Name: env.Name("key"), PublicKey: conformancePublicKey()}
	createKeyPair(t, env, compute, keys.Name)
	_, err = keypairs.Create(ctx, compute, keys).Extract()
	status(err, http.StatusConflict)
	repeat(func() error { return keypairs.Delete(ctx, compute, keys.Name, nil).ExtractErr() })

	id := bootServer(t, env, fixture, env.Name("server"), nil)
	status(servers.Start(ctx, compute, id).ExtractErr(), http.StatusConflict)
	require.NoError(t, servers.Stop(ctx, compute, id).ExtractErr())
	expectServerStatus(t, env, compute, id, "SHUTOFF")
	status(servers.Stop(ctx, compute, id).ExtractErr(), http.StatusConflict)
	_, err = volumeattach.Create(ctx, compute, id, volumeattach.CreateOpts{VolumeID: data.ID}).Extract()
	require.NoError(t, err)
	expectVolumeStatus(t, env, volume, data.ID, "in-use")
	_, err = volumeattach.Create(ctx, compute, id, volumeattach.CreateOpts{VolumeID: data.ID}).Extract()
	status(err, http.StatusBadRequest)
	detach := func() error { return volumeattach.Delete(ctx, compute, id, data.ID).ExtractErr() }
	require.NoError(t, detach())
	expectVolumeStatus(t, env, volume, data.ID, "available")
	status(detach(), http.StatusNotFound)
	status(servers.ConfirmResize(ctx, compute, id).ExtractErr(), http.StatusConflict)
	repeat(func() error { return servers.Delete(ctx, compute, id).ExtractErr() })
	status(servers.Get(ctx, compute, id).Err, http.StatusNotFound)
	status(servers.Stop(ctx, compute, id).ExtractErr(), http.StatusNotFound)

	repeat(func() error { return volumes.Delete(ctx, volume, data.ID, nil).ExtractErr() })
	status(volumes.Get(ctx, volume, data.ID).Err, http.StatusNotFound)

	own, subnet := createNetworkWithSubnet(t, env, network)
	router := createRouter(t, env, network, nil)
	interfaced := routers.AddInterfaceOpts{SubnetID: subnet.ID}
	_, err = routers.AddInterface(ctx, network, router.ID, interfaced).Extract()
	require.NoError(t, err)
	_, err = routers.AddInterface(ctx, network, router.ID, interfaced).Extract()
	status(err, http.StatusBadRequest)
	remove := routers.RemoveInterfaceOpts{SubnetID: subnet.ID}
	_, err = routers.RemoveInterface(ctx, network, router.ID, remove).Extract()
	require.NoError(t, err)
	_, err = routers.RemoveInterface(ctx, network, router.ID, remove).Extract()
	status(err, http.StatusNotFound)
	repeat(func() error { return routers.Delete(ctx, network, router.ID).ExtractErr() })

	var group *groups.SecGroup
	env.Quietly(func() { group = createSecurityGroup(t, env, network, "group") })
	rule := rules.CreateOpts{
		SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
		Protocol: rules.ProtocolTCP, PortRangeMin: 22, PortRangeMax: 22,
	}
	created, err := rules.Create(ctx, network, rule).Extract()
	require.NoError(t, err)
	_, err = rules.Create(ctx, network, rule).Extract()
	status(err, http.StatusConflict)
	repeat(func() error { return rules.Delete(ctx, network, created.ID).ExtractErr() })
	repeat(func() error { return groups.Delete(ctx, network, group.ID).ExtractErr() })

	port := createPort(t, env, network, own.ID, "port")
	repeat(func() error { return ports.Delete(ctx, network, port.ID).ExtractErr() })
	repeat(func() error { return networks.Delete(ctx, network, own.ID).ExtractErr() })
	status(floatingips.Delete(ctx, network, missingComputeID).ExtractErr(), http.StatusNotFound)
}
