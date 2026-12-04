package conformance

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/attachinterfaces"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/availabilityzones"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/keypairs"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/limits"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/secgroups"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servergroups"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	missingComputeID = "00000000-0000-4000-8000-000000000000"
	tinyFlavorID     = "1"
)

func computeServerLifecycle(t *testing.T, env *Env) {
	primary := env.Primary()
	client := primary.Compute()
	var flavorID, imageID, networkID string
	keyName := env.Name("key")
	env.Quietly(func() {
		flavorID = smallestFlavor(t, env, client)
		imageID = uploadedImage(t, env, primary.Image())
		network, _ := createNetworkWithSubnet(t, env, primary.Network())
		networkID = network.ID
		createKeyPair(t, env, client, keyName)
	})
	env.Alias(flavorID, "flavor")
	env.Alias(imageID, "image")
	env.Alias(networkID, "network")
	name := env.Name("server")
	networks := []servers.Network{{UUID: networkID}}

	created, err := servers.Create(env.Ctx(), client, keypairs.CreateOptsExt{
		CreateOptsBuilder: servers.CreateOpts{
			Name:      name,
			ImageRef:  imageID,
			FlavorRef: flavorID,
			Networks:  networks,
			Metadata:  map[string]string{"role": "conformance"},
		},
		KeyName: keyName,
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
	assert.Equal(t, keyName, fetched.KeyName)
	assert.Equal(t, map[string]string{"role": "conformance"}, fetched.Metadata)
	assert.Contains(t, fetched.Addresses, env.Name("network"))

	listServersByName(t, env, client, name, created.ID)
	listServerSummariesByName(t, env, client, name, created.ID)
	readServerAddresses(t, env, client, created.ID)

	renamed := env.Name("server-renamed")
	updated, err := servers.Update(env.Ctx(), client, created.ID, servers.UpdateOpts{Name: renamed}).Extract()
	require.NoError(t, err)

	assert.Equal(t, renamed, updated.Name)
	listServersByName(t, env, client, renamed, created.ID)

	changeServerMetadata(t, env, client, created.ID)
	changeServerPower(t, env, client, created.ID)
	listServerActions(t, env, client, created.ID)
	rejectServerRequests(t, env, client, imageID, flavorID, networks)
	hideServerFromAltProject(t, env, renamed, created.ID)

	require.NoError(t, servers.Delete(env.Ctx(), client, created.ID).ExtractErr())
	env.PollUntilGone("deleted server", func(ctx context.Context) error {
		return servers.Get(ctx, client, created.ID).Err
	})
	err = servers.Delete(env.Ctx(), client, created.ID).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func listServersByName(t *testing.T, env *Env, client *gophercloud.ServiceClient, name, id string) {
	t.Helper()
	for _, opts := range []servers.ListOpts{
		{Name: "^" + name + "$"},
		{Name: "^" + name + "$", Status: "ACTIVE"},
	} {
		pages, err := servers.List(client, opts).AllPages(env.Ctx())
		require.NoError(t, err)
		listed, err := servers.ExtractServers(pages)
		require.NoError(t, err)

		require.Len(t, listed, 1)
		assert.Equal(t, id, listed[0].ID)
	}
	pages, err := servers.List(client, servers.ListOpts{Name: "^" + name + "$", Status: "SHUTOFF"}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := servers.ExtractServers(pages)
	require.NoError(t, err)

	assert.Empty(t, listed)
}

func listServerSummariesByName(t *testing.T, env *Env, client *gophercloud.ServiceClient, name, id string) {
	t.Helper()
	pages, err := servers.ListSimple(client, servers.ListOpts{Name: "^" + name + "$"}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := servers.ExtractServers(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, id, listed[0].ID)
	assert.Equal(t, name, listed[0].Name)
}

func readServerAddresses(t *testing.T, env *Env, client *gophercloud.ServiceClient, id string) {
	t.Helper()
	pages, err := servers.ListAddresses(client, id).AllPages(env.Ctx())
	require.NoError(t, err)
	addresses, err := servers.ExtractAddresses(pages)
	require.NoError(t, err)

	assert.Len(t, addresses[env.Name("network")], 1)
}

func changeServerMetadata(t *testing.T, env *Env, client *gophercloud.ServiceClient, id string) {
	t.Helper()
	merged, err := servers.UpdateMetadata(env.Ctx(), client, id, servers.MetadataOpts{"tier": "web"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"role": "conformance", "tier": "web"}, merged)

	item, err := servers.Metadatum(env.Ctx(), client, id, "tier").Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"tier": "web"}, item)

	written, err := servers.CreateMetadatum(env.Ctx(), client, id, servers.MetadatumOpts{"zone": "a"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"zone": "a"}, written)

	require.NoError(t, servers.DeleteMetadatum(env.Ctx(), client, id, "zone").ExtractErr())
	_, err = servers.Metadatum(env.Ctx(), client, id, "zone").Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	replaced, err := servers.ResetMetadata(env.Ctx(), client, id, servers.MetadataOpts{"role": "replaced"}).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"role": "replaced"}, replaced)

	current, err := servers.Metadata(env.Ctx(), client, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"role": "replaced"}, current)
}

func changeServerPower(t *testing.T, env *Env, client *gophercloud.ServiceClient, id string) {
	t.Helper()
	require.NoError(t, servers.Stop(env.Ctx(), client, id).ExtractErr())
	env.Poll("stopped server", func(ctx context.Context) error {
		return waitForServer(ctx, client, id, "SHUTOFF")
	})
	stopped, err := servers.Get(env.Ctx(), client, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, "SHUTOFF", stopped.Status)

	err = servers.Stop(env.Ctx(), client, id).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	err = servers.Reboot(env.Ctx(), client, id, servers.RebootOpts{Type: servers.SoftReboot}).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	require.NoError(t, servers.Start(env.Ctx(), client, id).ExtractErr())
	env.Poll("started server", func(ctx context.Context) error {
		return waitForServer(ctx, client, id, "ACTIVE")
	})

	require.NoError(t, servers.Reboot(env.Ctx(), client, id, servers.RebootOpts{Type: servers.SoftReboot}).ExtractErr())
	env.Poll("rebooted server", func(ctx context.Context) error {
		return waitForServer(ctx, client, id, "ACTIVE")
	})
	err = servers.Start(env.Ctx(), client, id).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
}

func listServerActions(t *testing.T, env *Env, client *gophercloud.ServiceClient, id string) {
	t.Helper()
	pages, err := instanceactions.List(client, id, nil).AllPages(env.Ctx())
	require.NoError(t, err)
	actions, err := instanceactions.ExtractInstanceActions(pages)
	require.NoError(t, err)

	names := make([]string, len(actions))
	for i, action := range actions {
		names[i] = action.Action
	}
	assert.Equal(t, []string{"reboot", "start", "stop", "create"}, names)
}

func rejectServerRequests(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, imageID, flavorID string, networks []servers.Network,
) {
	t.Helper()
	err := servers.Get(env.Ctx(), client, missingComputeID).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = servers.Stop(env.Ctx(), client, missingComputeID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	for _, opts := range []servers.CreateOpts{
		{Name: env.Name("bad-flavor"), ImageRef: imageID, FlavorRef: "sscf-missing-flavor", Networks: networks},
		{Name: env.Name("bad-image"), ImageRef: missingComputeID, FlavorRef: flavorID, Networks: networks},
	} {
		_, err := servers.Create(env.Ctx(), client, opts, nil).Extract()
		assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	}
}

func hideServerFromAltProject(t *testing.T, env *Env, name, id string) {
	t.Helper()
	alt := env.Alt().Compute()

	err := servers.Get(env.Ctx(), alt, id).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = servers.Delete(env.Ctx(), alt, id).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = servers.Stop(env.Ctx(), alt, id).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	pages, err := servers.List(alt, servers.ListOpts{Name: "^" + name + "$"}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := servers.ExtractServers(pages)
	require.NoError(t, err)
	assert.Empty(t, listed)
}

func computeFlavorsAndKeypairs(t *testing.T, env *Env) {
	client := env.Primary().Compute()

	flavor, err := flavors.Get(env.Ctx(), client, tinyFlavorID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "m1.tiny", flavor.Name)

	_, err = flavors.ListExtraSpecs(env.Ctx(), client, tinyFlavorID).Extract()
	require.NoError(t, err)

	err = flavors.Get(env.Ctx(), client, "sscf-missing-flavor").Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	pages, err := availabilityzones.List(client).AllPages(env.Ctx())
	require.NoError(t, err)
	zones, err := availabilityzones.ExtractAvailabilityZones(pages)
	require.NoError(t, err)
	require.Len(t, zones, 1)
	assert.Equal(t, "nova", zones[0].ZoneName)

	name := env.Name("key")
	created := createKeyPair(t, env, client, name)
	assert.Equal(t, name, created.Name)

	fetched, err := keypairs.Get(env.Ctx(), client, name, nil).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.Fingerprint, fetched.Fingerprint)

	pages, err = keypairs.List(client, nil).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := keypairs.ExtractKeyPairs(pages)
	require.NoError(t, err)
	assert.Contains(t, keyPairNames(listed), name)

	_, err = keypairs.Create(env.Ctx(), client, keypairs.CreateOpts{Name: name, PublicKey: conformancePublicKey()}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	err = keypairs.Get(env.Ctx(), env.Alt().Compute(), name, nil).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	require.NoError(t, keypairs.Delete(env.Ctx(), client, name, nil).ExtractErr())
	err = keypairs.Get(env.Ctx(), client, name, nil).Err
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	err = keypairs.Delete(env.Ctx(), client, name, nil).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func createKeyPair(t *testing.T, env *Env, client *gophercloud.ServiceClient, name string) *keypairs.KeyPair {
	t.Helper()
	created, err := keypairs.Create(env.Ctx(), client, keypairs.CreateOpts{
		Name:      name,
		PublicKey: conformancePublicKey(),
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("key pair "+name, func(ctx context.Context) error {
		return keypairs.Delete(ctx, client, name, nil).ExtractErr()
	})
	return created
}

func conformancePublicKey() string {
	public := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize)).Public().(ed25519.PublicKey)
	var blob []byte
	for _, field := range [][]byte{[]byte("ssh-ed25519"), public} {
		blob = binary.BigEndian.AppendUint32(blob, uint32(len(field)))
		blob = append(blob, field...)
	}
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob) + " sscf"
}

func keyPairNames(pairs []keypairs.KeyPair) []string {
	names := make([]string, len(pairs))
	for i, pair := range pairs {
		names[i] = pair.Name
	}
	return names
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

type computeFixture struct {
	client    *gophercloud.ServiceClient
	flavorID  string
	imageID   string
	networkID string
}

func prepareCompute(t *testing.T, env *Env) computeFixture {
	t.Helper()
	primary := env.Primary()
	fixture := computeFixture{client: primary.Compute()}
	env.Quietly(func() {
		fixture.flavorID = smallestFlavor(t, env, fixture.client)
		fixture.imageID = uploadedImage(t, env, primary.Image())
		network, _ := createNetworkWithSubnet(t, env, primary.Network())
		fixture.networkID = network.ID
	})
	env.Alias(fixture.flavorID, "flavor")
	env.Alias(fixture.imageID, "image")
	env.Alias(fixture.networkID, "network")
	return fixture
}

func bootServer(
	t *testing.T, env *Env, fixture computeFixture, name string, hints servers.SchedulerHintOptsBuilder,
) string {
	t.Helper()
	client := fixture.client
	created, err := servers.Create(env.Ctx(), client, servers.CreateOpts{
		Name:      name,
		ImageRef:  fixture.imageID,
		FlavorRef: fixture.flavorID,
		Networks:  []servers.Network{{UUID: fixture.networkID}},
	}, hints).Extract()
	require.NoError(t, err)
	cleanupServer(env, client, created.ID)
	env.Poll("active server", func(ctx context.Context) error {
		return waitForServer(ctx, client, created.ID, "ACTIVE")
	})
	return created.ID
}

func cleanupServer(env *Env, client *gophercloud.ServiceClient, id string) {
	env.Cleanup("server "+id, func(ctx context.Context) error {
		if err := servers.Delete(ctx, client, id).ExtractErr(); err != nil {
			return err
		}
		return waitUntilGone(ctx, func(ctx context.Context) error {
			return servers.Get(ctx, client, id).Err
		})
	})
}

func deleteServer(t *testing.T, env *Env, client *gophercloud.ServiceClient, id string) {
	t.Helper()
	require.NoError(t, servers.Delete(env.Ctx(), client, id).ExtractErr())
	env.PollUntilGone("deleted server", func(ctx context.Context) error {
		return servers.Get(ctx, client, id).Err
	})
}

func expectServerStatus(t *testing.T, env *Env, client *gophercloud.ServiceClient, id, status string) *servers.Server {
	t.Helper()
	env.Poll(status+" server", func(ctx context.Context) error {
		return waitForServer(ctx, client, id, status)
	})
	fetched, err := servers.Get(env.Ctx(), client, id).Extract()
	require.NoError(t, err)
	assert.Equal(t, status, fetched.Status)
	return fetched
}

func assertStatusCode(t *testing.T, err error, code int) {
	t.Helper()
	assert.True(t, gophercloud.ResponseCodeIs(err, code), "expected %d: %v", code, err)
}

func actionNames(t *testing.T, env *Env, client *gophercloud.ServiceClient, id string) []instanceactions.InstanceAction {
	t.Helper()
	pages, err := instanceactions.List(client, id, nil).AllPages(env.Ctx())
	require.NoError(t, err)
	actions, err := instanceactions.ExtractInstanceActions(pages)
	require.NoError(t, err)
	return actions
}

func namesOf(actions []instanceactions.InstanceAction) []string {
	names := make([]string, len(actions))
	for i, action := range actions {
		names[i] = action.Action
	}
	return names
}

func computeServerStates(t *testing.T, env *Env) {
	fixture := prepareCompute(t, env)
	client := fixture.client
	id := bootServer(t, env, fixture, env.Name("server"), nil)

	require.NoError(t, servers.Pause(env.Ctx(), client, id).ExtractErr())
	expectServerStatus(t, env, client, id, "PAUSED")
	assertStatusCode(t, servers.Pause(env.Ctx(), client, id).ExtractErr(), http.StatusConflict)
	assertStatusCode(t, servers.Stop(env.Ctx(), client, id).ExtractErr(), http.StatusConflict)
	require.NoError(t, servers.Unpause(env.Ctx(), client, id).ExtractErr())
	expectServerStatus(t, env, client, id, "ACTIVE")
	assertStatusCode(t, servers.Unpause(env.Ctx(), client, id).ExtractErr(), http.StatusConflict)

	require.NoError(t, servers.Suspend(env.Ctx(), client, id).ExtractErr())
	expectServerStatus(t, env, client, id, "SUSPENDED")
	assertStatusCode(t, servers.Suspend(env.Ctx(), client, id).ExtractErr(), http.StatusConflict)
	require.NoError(t, servers.Resume(env.Ctx(), client, id).ExtractErr())
	expectServerStatus(t, env, client, id, "ACTIVE")
	assertStatusCode(t, servers.Resume(env.Ctx(), client, id).ExtractErr(), http.StatusConflict)

	require.NoError(t, servers.Lock(env.Ctx(), client, id).ExtractErr())
	assertStatusCode(t, servers.Stop(env.Ctx(), client, id).ExtractErr(), http.StatusConflict)
	assertStatusCode(t, servers.Pause(env.Ctx(), client, id).ExtractErr(), http.StatusConflict)
	assertStatusCode(t, servers.Delete(env.Ctx(), client, id).ExtractErr(), http.StatusConflict)
	assertStatusCode(t, servers.Lock(env.Ctx(), env.Alt().Compute(), id).ExtractErr(), http.StatusNotFound)
	require.NoError(t, servers.Unlock(env.Ctx(), client, id).ExtractErr())

	rescued, err := servers.Rescue(env.Ctx(), client, id, servers.RescueOpts{}).Extract()
	require.NoError(t, err)
	assert.NotEmpty(t, rescued)
	expectServerStatus(t, env, client, id, "RESCUE")
	_, err = servers.Rescue(env.Ctx(), client, id, servers.RescueOpts{}).Extract()
	assertStatusCode(t, err, http.StatusConflict)
	require.NoError(t, servers.Unrescue(env.Ctx(), client, id).ExtractErr())
	expectServerStatus(t, env, client, id, "ACTIVE")
	assertStatusCode(t, servers.Unrescue(env.Ctx(), client, id).ExtractErr(), http.StatusConflict)

	_, err = servers.ShowConsoleOutput(env.Ctx(), client, id, servers.ShowConsoleOutputOpts{Length: 2}).Extract()
	require.NoError(t, err)
	_, err = servers.ShowConsoleOutput(env.Ctx(), client, missingComputeID, servers.ShowConsoleOutputOpts{}).Extract()
	assertStatusCode(t, err, http.StatusNotFound)
	assertStatusCode(t, servers.Pause(env.Ctx(), client, missingComputeID).ExtractErr(), http.StatusNotFound)

	actions := actionNames(t, env, client, id)
	assert.Equal(t, []string{
		"unrescue", "rescue", "unlock", "lock", "resume", "suspend", "unpause", "pause", "create",
	}, namesOf(actions))
	require.NotEmpty(t, actions)
	action, err := instanceactions.Get(env.Ctx(), client, id, actions[0].RequestID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "unrescue", action.Action)

	deleteServer(t, env, client, id)
}

func computeServerResizeRebuild(t *testing.T, env *Env) {
	fixture := prepareCompute(t, env)
	client := fixture.client
	var resizeFlavorID string
	env.Quietly(func() {
		resizeFlavorID = nextLargerFlavor(t, env, client, fixture.flavorID)
	})
	env.Alias(resizeFlavorID, "resize-flavor")
	id := bootServer(t, env, fixture, env.Name("server"), nil)

	err := servers.Resize(env.Ctx(), client, id, servers.ResizeOpts{FlavorRef: fixture.flavorID}).ExtractErr()
	assertStatusCode(t, err, http.StatusBadRequest)
	err = servers.Resize(env.Ctx(), client, id, servers.ResizeOpts{FlavorRef: "sscf-missing-flavor"}).ExtractErr()
	assertStatusCode(t, err, http.StatusBadRequest)
	assertStatusCode(t, servers.ConfirmResize(env.Ctx(), client, id).ExtractErr(), http.StatusConflict)

	require.NoError(t, servers.Resize(env.Ctx(), client, id, servers.ResizeOpts{FlavorRef: resizeFlavorID}).ExtractErr())
	resized := expectServerStatus(t, env, client, id, "VERIFY_RESIZE")
	assert.Equal(t, resizeFlavorID, resized.Flavor["id"])
	require.NoError(t, servers.RevertResize(env.Ctx(), client, id).ExtractErr())
	reverted := expectServerStatus(t, env, client, id, "ACTIVE")
	assert.Equal(t, fixture.flavorID, reverted.Flavor["id"])

	require.NoError(t, servers.Resize(env.Ctx(), client, id, servers.ResizeOpts{FlavorRef: resizeFlavorID}).ExtractErr())
	expectServerStatus(t, env, client, id, "VERIFY_RESIZE")
	require.NoError(t, servers.ConfirmResize(env.Ctx(), client, id).ExtractErr())
	confirmed := expectServerStatus(t, env, client, id, "ACTIVE")
	assert.Equal(t, resizeFlavorID, confirmed.Flavor["id"])

	rebuiltName := env.Name("server-rebuilt")
	rebuilt, err := servers.Rebuild(env.Ctx(), client, id, servers.RebuildOpts{
		ImageRef: fixture.imageID,
		Name:     rebuiltName,
		Metadata: map[string]string{"rebuilt": "yes"},
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, rebuiltName, rebuilt.Name)
	afterRebuild := expectServerStatus(t, env, client, id, "ACTIVE")
	assert.Equal(t, map[string]string{"rebuilt": "yes"}, afterRebuild.Metadata)
	_, err = servers.Rebuild(env.Ctx(), client, id, servers.RebuildOpts{ImageRef: missingComputeID}).Extract()
	assertStatusCode(t, err, http.StatusBadRequest)

	snapshotServer(t, env, fixture, id)

	require.NoError(t, servers.Shelve(env.Ctx(), client, id).ExtractErr())
	expectServerStatus(t, env, client, id, "SHELVED_OFFLOADED")
	assertStatusCode(t, servers.Shelve(env.Ctx(), client, id).ExtractErr(), http.StatusConflict)
	require.NoError(t, servers.Unshelve(env.Ctx(), client, id, servers.UnshelveOpts{}).ExtractErr())
	expectServerStatus(t, env, client, id, "ACTIVE")

	assert.Equal(t, []string{
		"unshelve", "shelve", "createImage", "rebuild", "confirmResize", "resize", "revertResize", "resize", "create",
	}, namesOf(actionNames(t, env, client, id)))

	deleteServer(t, env, client, id)
}

func snapshotServer(t *testing.T, env *Env, fixture computeFixture, id string) {
	t.Helper()
	var imageClient *gophercloud.ServiceClient
	env.Quietly(func() {
		imageClient = env.Primary().Image()
	})
	result := servers.CreateImage(env.Ctx(), fixture.client, id, servers.CreateImageOpts{
		Name:     env.Name("snapshot"),
		Metadata: map[string]string{"purpose": "conformance"},
	})
	imageID, err := result.ExtractImageID()
	require.NoError(t, err)
	env.Cleanup("image "+imageID, func(ctx context.Context) error {
		return images.Delete(ctx, imageClient, imageID).ExtractErr()
	})
	env.Alias(imageID, "snapshot")
	env.Poll("finished snapshot", func(ctx context.Context) error {
		return waitForServerTask(ctx, fixture.client, id)
	})
	var snapshot *images.Image
	env.Quietly(func() {
		snapshot, err = images.Get(env.Ctx(), imageClient, imageID).Extract()
		require.NoError(t, err)
		require.NoError(t, images.Delete(env.Ctx(), imageClient, imageID).ExtractErr())
	})

	assert.Equal(t, env.Name("snapshot"), snapshot.Name)
	assert.Equal(t, "snapshot", snapshot.Properties["image_type"])
	assert.Equal(t, id, snapshot.Properties["instance_uuid"])
	assert.Equal(t, fixture.imageID, snapshot.Properties["base_image_ref"])
	assert.Equal(t, "conformance", snapshot.Properties["purpose"])
}

func waitForServerTask(ctx context.Context, client *gophercloud.ServiceClient, id string) error {
	return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
		server, err := servers.Get(ctx, client, id).Extract()
		if err != nil {
			return false, err
		}
		return server.TaskState == "", nil
	})
}

func nextLargerFlavor(t *testing.T, env *Env, client *gophercloud.ServiceClient, smallestID string) string {
	t.Helper()
	pages, err := flavors.ListDetail(client, nil).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := flavors.ExtractFlavors(pages)
	require.NoError(t, err)

	var smallest flavors.Flavor
	for _, flavor := range listed {
		if flavor.ID == smallestID {
			smallest = flavor
		}
	}
	var next *flavors.Flavor
	for i, flavor := range listed {
		if flavor.ID == smallestID || flavor.RAM < smallest.RAM || flavor.Disk < smallest.Disk {
			continue
		}
		if next == nil || flavor.RAM < next.RAM || (flavor.RAM == next.RAM && flavor.Disk < next.Disk) {
			next = &listed[i]
		}
	}
	require.NotNil(t, next, "a second flavor to resize to")
	return next.ID
}

func computeServerNetworking(t *testing.T, env *Env) {
	fixture := prepareCompute(t, env)
	client := fixture.client
	var networkClient *gophercloud.ServiceClient
	var portID, groupID string
	groupName := env.Name("secgroup")
	env.Quietly(func() {
		networkClient = env.Primary().Network()
		port, err := ports.Create(env.Ctx(), networkClient, ports.CreateOpts{
			Name:      env.Name("port"),
			NetworkID: fixture.networkID,
		}).Extract()
		require.NoError(t, err)
		env.Cleanup("port "+port.ID, func(ctx context.Context) error {
			return ports.Delete(ctx, networkClient, port.ID).ExtractErr()
		})
		portID = port.ID
		group, err := groups.Create(env.Ctx(), networkClient, groups.CreateOpts{Name: groupName}).Extract()
		require.NoError(t, err)
		env.Cleanup("security group "+group.ID, func(ctx context.Context) error {
			return groups.Delete(ctx, networkClient, group.ID).ExtractErr()
		})
		groupID = group.ID
	})
	env.Alias(portID, "port")
	env.Alias(groupID, "secgroup")
	id := bootServer(t, env, fixture, env.Name("server"), nil)

	pages, err := attachinterfaces.List(client, id).AllPages(env.Ctx())
	require.NoError(t, err)
	interfaces, err := attachinterfaces.ExtractInterfaces(pages)
	require.NoError(t, err)
	require.Len(t, interfaces, 1)
	assert.Equal(t, fixture.networkID, interfaces[0].NetID)

	attached, err := attachinterfaces.Create(env.Ctx(), client, id, attachinterfaces.CreateOpts{PortID: portID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, portID, attached.PortID)
	env.Poll("attached interface", func(ctx context.Context) error {
		return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
			err := attachinterfaces.Get(ctx, client, id, portID).Err
			if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
				return false, nil
			}
			return err == nil, err
		})
	})
	shown, err := attachinterfaces.Get(env.Ctx(), client, id, portID).Extract()
	require.NoError(t, err)
	assert.Equal(t, fixture.networkID, shown.NetID)
	err = attachinterfaces.Get(env.Ctx(), client, id, missingComputeID).Err
	assertStatusCode(t, err, http.StatusNotFound)

	require.NoError(t, attachinterfaces.Delete(env.Ctx(), client, id, portID).ExtractErr())
	env.Poll("detached interface", func(ctx context.Context) error {
		return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
			err := attachinterfaces.Get(ctx, client, id, portID).Err
			if gophercloud.ResponseCodeIs(err, http.StatusNotFound) {
				return true, nil
			}
			return false, err
		})
	})
	var detached *ports.Port
	env.Quietly(func() {
		detached, err = ports.Get(env.Ctx(), networkClient, portID).Extract()
		require.NoError(t, err)
	})
	assert.Empty(t, detached.DeviceID)

	require.NoError(t, secgroups.AddServer(env.Ctx(), client, id, groupName).ExtractErr())
	assert.ElementsMatch(t, []string{"default", groupName}, serverSecurityGroupNames(t, env, client, id))
	require.NoError(t, secgroups.RemoveServer(env.Ctx(), client, id, groupName).ExtractErr())
	assert.Equal(t, []string{"default"}, serverSecurityGroupNames(t, env, client, id))
	assertStatusCode(t, secgroups.RemoveServer(env.Ctx(), client, id, groupName).ExtractErr(), http.StatusNotFound)
	err = secgroups.AddServer(env.Ctx(), client, id, env.Name("missing-secgroup")).ExtractErr()
	assertStatusCode(t, err, http.StatusNotFound)

	deleteServer(t, env, client, id)
}

func serverSecurityGroupNames(t *testing.T, env *Env, client *gophercloud.ServiceClient, id string) []string {
	t.Helper()
	pages, err := secgroups.ListByServer(client, id).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := secgroups.ExtractSecurityGroups(pages)
	require.NoError(t, err)
	names := make([]string, len(listed))
	for i, group := range listed {
		names[i] = group.Name
	}
	return names
}

func computeServerGroupsLimits(t *testing.T, env *Env) {
	fixture := prepareCompute(t, env)
	client := fixture.client

	limit, err := limits.Get(env.Ctx(), client, nil).Extract()
	require.NoError(t, err)
	assert.NotZero(t, limit.Absolute.MaxTotalInstances)

	group, err := servergroups.Create(env.Ctx(), client, servergroups.CreateOpts{
		Name:     env.Name("group"),
		Policies: []string{"anti-affinity"},
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("server group "+group.ID, func(ctx context.Context) error {
		return servergroups.Delete(ctx, client, group.ID).ExtractErr()
	})
	assert.Equal(t, []string{"anti-affinity"}, group.Policies)

	id := bootServer(t, env, fixture, env.Name("server"), servers.SchedulerHintOpts{Group: group.ID})
	fetched, err := servergroups.Get(env.Ctx(), client, group.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{id}, fetched.Members)

	pages, err := servergroups.List(client, nil).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := servergroups.ExtractServerGroups(pages)
	require.NoError(t, err)
	listedIDs := make([]string, len(listed))
	for i, item := range listed {
		listedIDs[i] = item.ID
	}
	assert.Contains(t, listedIDs, group.ID)

	err = servergroups.Get(env.Ctx(), env.Alt().Compute(), group.ID).Err
	assertStatusCode(t, err, http.StatusNotFound)
	_, err = servergroups.Create(env.Ctx(), client, servergroups.CreateOpts{
		Name:     env.Name("bad-group"),
		Policies: []string{"sscf-unknown"},
	}).Extract()
	assertStatusCode(t, err, http.StatusBadRequest)

	used, err := limits.Get(env.Ctx(), client, nil).Extract()
	require.NoError(t, err)
	assert.NotZero(t, used.Absolute.TotalInstancesUsed)
	assert.NotZero(t, used.Absolute.TotalServerGroupsUsed)

	deleteServer(t, env, client, id)
	require.NoError(t, servergroups.Delete(env.Ctx(), client, group.ID).ExtractErr())
	err = servergroups.Get(env.Ctx(), client, group.ID).Err
	assertStatusCode(t, err, http.StatusNotFound)
}

func computeServerVolumes(t *testing.T, env *Env) {
	fixture := prepareCompute(t, env)
	client := fixture.client
	var volumeID string
	env.Quietly(func() {
		volumeClient := env.Primary().Volume()
		volumeID = createAvailableVolume(t, env, volumeClient, volumes.CreateOpts{Name: env.Name("volume"), Size: 1}).ID
	})
	env.Alias(volumeID, "volume")
	id := bootServer(t, env, fixture, env.Name("server"), nil)

	pages, err := volumeattach.List(client, id).AllPages(env.Ctx())
	require.NoError(t, err)
	attachments, err := volumeattach.ExtractVolumeAttachments(pages)
	require.NoError(t, err)
	assert.Empty(t, attachments)

	err = volumeattach.Get(env.Ctx(), client, id, volumeID).Err
	assertStatusCode(t, err, http.StatusNotFound)
	err = volumeattach.Delete(env.Ctx(), client, id, volumeID).ExtractErr()
	assertStatusCode(t, err, http.StatusNotFound)
	_, err = volumeattach.Create(env.Ctx(), client, id, volumeattach.CreateOpts{VolumeID: missingComputeID}).Extract()
	assertStatusCode(t, err, http.StatusNotFound)
	_, err = volumeattach.Create(env.Ctx(), client, id, volumeattach.CreateOpts{
		VolumeID: volumeID,
		Device:   "sscf-device",
	}).Extract()
	assertStatusCode(t, err, http.StatusBadRequest)
	_, err = volumeattach.Create(env.Ctx(), client, missingComputeID, volumeattach.CreateOpts{VolumeID: volumeID}).Extract()
	assertStatusCode(t, err, http.StatusNotFound)
	alt := env.Alt().Compute()
	_, err = volumeattach.Create(env.Ctx(), alt, id, volumeattach.CreateOpts{VolumeID: volumeID}).Extract()
	assertStatusCode(t, err, http.StatusNotFound)
	err = volumeattach.List(alt, id).EachPage(env.Ctx(), func(context.Context, pagination.Page) (bool, error) {
		return false, nil
	})
	assertStatusCode(t, err, http.StatusNotFound)

	deleteServer(t, env, client, id)
}
