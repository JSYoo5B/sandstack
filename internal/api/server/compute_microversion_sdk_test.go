package server_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/apiversions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/keypairs"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/tags"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type describedServerOpts struct {
	servers.CreateOptsBuilder
	Description string
}

func (opts describedServerOpts) ToServerCreateMap() (map[string]any, error) {
	body, err := opts.CreateOptsBuilder.ToServerCreateMap()
	if err != nil {
		return nil, err
	}
	body["server"].(map[string]any)["description"] = opts.Description
	return body, nil
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L436-L602
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/keypairs/requests.go#L68-L115
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/apiversions/requests.go#L10-L25
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L716-L726
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py#L35-L101
func TestGophercloudUsesComputeMicroversions(t *testing.T) {
	for _, test := range []struct {
		microversion string
		networks     any
	}{
		{"2.19", nil},
		{"latest", "auto"},
	} {
		microversion := test.microversion
		t.Run(microversion, func(t *testing.T) {
			instance := startServer(t, "")
			clients := newBootClients(t, instance)
			prepareBootNetwork(t, clients.network)
			compute := clients.compute
			compute.Microversion = microversion

			pages, err := apiversions.List(compute).AllPages(t.Context())
			require.NoError(t, err)
			versions, err := apiversions.ExtractAPIVersions(pages)
			require.NoError(t, err)
			created, err := servers.Create(t.Context(), compute, describedServerOpts{
				CreateOptsBuilder: servers.CreateOpts{
					Name: "described", ImageRef: fixtureImageID, FlavorRef: "1", Networks: test.networks,
				},
				Description: "web tier",
			}, nil).Extract()
			require.NoError(t, err)
			waitForServer(t, compute, created.ID, "ACTIVE")
			var described struct {
				Name        string  `json:"name"`
				Description *string `json:"description"`
				Locked      *bool   `json:"locked"`
			}
			require.NoError(t, servers.Get(t.Context(), compute, created.ID).ExtractInto(&described))
			pair, err := keypairs.Create(t.Context(), compute, keypairs.CreateOpts{
				Name: "typed", Type: "ssh", PublicKey: novaImportedKey,
			}).Extract()
			require.NoError(t, err)
			listed, err := keypairs.List(compute, nil).AllPages(t.Context())
			require.NoError(t, err)
			pairs, err := keypairs.ExtractKeyPairs(listed)
			require.NoError(t, err)

			require.Len(t, versions, 1)
			assert.Equal(t, "2.60", versions[0].Version)
			assert.Equal(t, "2.1", versions[0].MinVersion)
			assert.Equal(t, "described", described.Name)
			require.NotNil(t, described.Description)
			assert.Equal(t, "web tier", *described.Description)
			require.NotNil(t, described.Locked)
			assert.False(t, *described.Locked)
			assert.Equal(t, "ssh", pair.Type)
			assert.Equal(t, novaImportedFingerprint, pair.Fingerprint)
			require.Len(t, pairs, 1)
			assert.Equal(t, "ssh", pairs[0].Type)
			require.NoError(t, keypairs.Delete(t.Context(), compute, "typed", nil).ExtractErr())
		})
	}
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/tags/requests.go#L10-L88
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L76-L95
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_tags.py#L44-L231
func TestGophercloudManagesServerTags(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	compute := clients.compute
	ctx := t.Context()
	other := bootImageServer(t, compute, "other", fixtureImageID)
	compute.Microversion = "2.26"

	replaced, err := tags.ReplaceAll(ctx, compute, fixtureServerID, tags.ReplaceAllOpts{
		Tags: []string{"web", "blue"},
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, tags.Add(ctx, compute, fixtureServerID, "prod").ExtractErr())
	require.NoError(t, tags.Add(ctx, compute, fixtureServerID, "prod").ExtractErr())
	present, err := tags.Check(ctx, compute, fixtureServerID, "prod").Extract()
	require.NoError(t, err)
	absent, err := tags.Check(ctx, compute, fixtureServerID, "db").Extract()
	require.NoError(t, err)
	listed, err := tags.List(ctx, compute, fixtureServerID).Extract()
	require.NoError(t, err)
	server, err := servers.Get(ctx, compute, fixtureServerID).Extract()
	require.NoError(t, err)
	pages, err := servers.List(compute, servers.ListOpts{Tags: "web,prod"}).AllPages(ctx)
	require.NoError(t, err)
	filtered, err := servers.ExtractServers(pages)
	require.NoError(t, err)
	pages, err = servers.List(compute, servers.ListOpts{NotTagsAny: "web"}).AllPages(ctx)
	require.NoError(t, err)
	untagged, err := servers.ExtractServers(pages)
	require.NoError(t, err)
	require.NoError(t, tags.Delete(ctx, compute, fixtureServerID, "web").ExtractErr())
	missingErr := tags.Delete(ctx, compute, fixtureServerID, "web").ExtractErr()
	remaining, err := tags.List(ctx, compute, fixtureServerID).Extract()
	require.NoError(t, err)
	require.NoError(t, tags.DeleteAll(ctx, compute, fixtureServerID).ExtractErr())
	cleared, err := tags.List(ctx, compute, fixtureServerID).Extract()
	require.NoError(t, err)

	assert.Equal(t, []string{"blue", "web"}, replaced)
	assert.True(t, present)
	assert.False(t, absent)
	assert.Equal(t, []string{"blue", "prod", "web"}, listed)
	require.NotNil(t, server.Tags)
	assert.Equal(t, []string{"blue", "prod", "web"}, *server.Tags)
	require.Len(t, filtered, 1)
	assert.Equal(t, fixtureServerID, filtered[0].ID)
	require.Len(t, untagged, 1)
	assert.Equal(t, other, untagged[0].ID)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusNotFound))
	assert.Equal(t, []string{"blue", "prod"}, remaining)
	assert.Empty(t, cleared)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L462-L572
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L416-L425
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L2520-L2552
func TestGophercloudCreatesServersWithNetworkAllocation(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	compute := clients.compute
	ctx := t.Context()
	compute.Microversion = "2.37"

	for _, test := range []struct {
		networks  string
		addressed bool
	}{
		{"auto", true},
		{"none", false},
	} {
		t.Run(test.networks, func(t *testing.T) {
			created, err := servers.Create(ctx, compute, servers.CreateOpts{
				Name: test.networks, ImageRef: fixtureImageID, FlavorRef: "1", Networks: test.networks,
			}, nil).Extract()
			require.NoError(t, err)
			waitForServer(t, compute, created.ID, "ACTIVE")

			booted, err := servers.Get(ctx, compute, created.ID).Extract()

			require.NoError(t, err)
			if test.addressed {
				assert.Len(t, booted.Addresses, 1)
				assert.Len(t, serverPorts(t, clients.network, created.ID), 1)
			} else {
				assert.Empty(t, booted.Addresses)
				assert.Empty(t, serverPorts(t, clients.network, created.ID))
			}
		})
	}

	_, err := servers.Create(ctx, compute, servers.CreateOpts{
		Name: "implicit", ImageRef: fixtureImageID, FlavorRef: "1",
	}, nil).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest))

	second := newProjectClients(t, authenticateSecond(t, instance))
	image, err := images.Create(ctx, second.image, images.CreateOpts{
		Name: "second image", ContainerFormat: "bare", DiskFormat: "qcow2",
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, imagedata.Upload(ctx, second.image, image.ID,
		strings.NewReader(qcow2Text("second bytes"))).ExtractErr())
	second.compute.Microversion = "2.37"
	_, err = servers.Create(ctx, second.compute, servers.CreateOpts{
		Name: "isolated", ImageRef: image.ID, FlavorRef: "1", Networks: "auto",
	}, nil).Extract()
	require.Error(t, err)
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest))
	assert.Contains(t, err.Error(), "Unable to automatically allocate a network for project")
}

type keyPairPageOpts struct {
	query string
}

func (opts keyPairPageOpts) ToKeyPairListQuery() (string, error) {
	return opts.query, nil
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/keypairs/requests.go#L35-L66
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py#L177-L224
func TestGophercloudPagesKeyPairs(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	compute := clients.compute
	ctx := t.Context()
	compute.Microversion = "2.35"
	for _, name := range []string{"charlie", "alpha", "bravo"} {
		_, err := keypairs.Create(ctx, compute, keypairs.CreateOpts{Name: name, PublicKey: novaImportedKey}).Extract()
		require.NoError(t, err)
	}
	page := func(query string) []string {
		t.Helper()
		pages, err := keypairs.List(compute, keyPairPageOpts{query: query}).AllPages(ctx)
		require.NoError(t, err)
		pairs, err := keypairs.ExtractKeyPairs(pages)
		require.NoError(t, err)
		names := make([]string, len(pairs))
		for i, pair := range pairs {
			names[i] = pair.Name
		}
		return names
	}

	first := page("?limit=2")
	rest := page("?limit=2&marker=" + first[len(first)-1])
	_, missingErr := keypairs.List(compute, keyPairPageOpts{query: "?marker=delta"}).AllPages(ctx)

	assert.Equal(t, []string{"alpha", "bravo"}, first)
	assert.Equal(t, []string{"charlie"}, rest)
	assert.True(t, gophercloud.ResponseCodeIs(missingErr, http.StatusBadRequest))
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/results.go#L133-L152
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/volumeattach/requests.go#L21-L60
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L652-L673
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1474-L1479
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L197-L232
func TestGophercloudUsesComputeMicroversionsThrough250(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	imageClient := newSnapshotImageClient(t, provider)
	prepareBootNetwork(t, clients.network)
	compute := clients.compute
	serverID := bootImageServer(t, compute, "embedded", fixtureImageID)
	ctx := t.Context()

	compute.Microversion = "2.47"
	server, err := servers.Get(ctx, compute, serverID).Extract()
	compute.Microversion = "2.45"
	imageID, imageErr := servers.CreateImage(ctx, compute, serverID, servers.CreateImageOpts{
		Name: "embedded-snap",
	}).ExtractImageID()
	compute.Microversion = "2.49"
	attachment, attachErr := volumeattach.Create(ctx, compute, serverID, volumeattach.CreateOpts{
		VolumeID: fixtureVolumeID, Tag: "data",
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"vcpus": float64(1), "ram": float64(512), "disk": float64(1), "ephemeral": float64(0),
		"swap": float64(0), "original_name": "m1.tiny", "extra_specs": map[string]any{},
	}, server.Flavor)
	require.NoError(t, imageErr)
	assert.Equal(t, "embedded-snap", waitForImage(t, imageClient, imageID).Name)
	require.NoError(t, attachErr)
	assert.Equal(t, fixtureVolumeID, attachment.VolumeID)
	assert.Equal(t, serverID, attachment.ServerID)
}

type keyNameRebuildOpts struct {
	servers.RebuildOptsBuilder
	KeyName string
}

func (opts keyNameRebuildOpts) ToServerRebuildMap() (map[string]any, error) {
	body, err := opts.RebuildOptsBuilder.ToServerRebuildMap()
	if err != nil {
		return nil, err
	}
	body["rebuild"].(map[string]any)["key_name"] = opts.KeyName
	return body, nil
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/servers/requests.go#L497-L500
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/instanceactions/request.go#L20-L52
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L767-L768
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1291-L1295
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/instance_actions.py#L96-L139
func TestGophercloudUsesComputeMicroversionsThrough260(t *testing.T) {
	instance := startServer(t, "")
	compute := newBootClients(t, instance).compute
	ctx := t.Context()

	compute.Microversion = "2.52"
	created, createErr := servers.Create(ctx, compute, servers.CreateOpts{
		Name: "tagged", ImageRef: fixtureImageID, FlavorRef: "1", Networks: "none", Tags: []string{"web", "db"},
	}, nil).Extract()
	require.NoError(t, createErr)
	waitForServer(t, compute, created.ID, "ACTIVE")
	tagged, taggedErr := servers.Get(ctx, compute, created.ID).Extract()
	compute.Microversion = "2.54"
	_, keyErr := keypairs.Create(ctx, compute, keypairs.CreateOpts{Name: "deploy", PublicKey: novaImportedKey}).Extract()
	rebuilt, rebuildErr := servers.Rebuild(ctx, compute, created.ID, keyNameRebuildOpts{
		RebuildOptsBuilder: servers.RebuildOpts{ImageRef: fixtureImageID}, KeyName: "deploy",
	}).Extract()
	compute.Microversion = "2.58"
	since := time.Now().Add(-time.Hour)
	pages, listErr := instanceactions.List(compute, created.ID, instanceactions.ListOpts{
		Limit: 1, ChangesSince: &since,
	}).AllPages(ctx)
	require.NoError(t, listErr)
	actions, extractErr := instanceactions.ExtractInstanceActions(pages)
	compute.Microversion = "latest"
	described, describeErr := servers.Get(ctx, compute, created.ID).Extract()

	require.NoError(t, taggedErr)
	require.NotNil(t, tagged.Tags)
	assert.Equal(t, []string{"db", "web"}, *tagged.Tags)
	require.NoError(t, keyErr)
	require.NoError(t, rebuildErr)
	assert.Equal(t, "deploy", rebuilt.KeyName)
	require.NoError(t, extractErr)
	require.Len(t, actions, 1)
	assert.Equal(t, "rebuild", actions[0].Action)
	require.NoError(t, describeErr)
	assert.Equal(t, "deploy", described.KeyName)
}
