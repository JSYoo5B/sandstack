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
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/availabilityzones"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/keypairs"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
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
