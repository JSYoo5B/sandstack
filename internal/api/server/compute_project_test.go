package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type projectClients struct {
	bootClients
	image *gophercloud.ServiceClient
}

func newProjectClients(t *testing.T, provider *gophercloud.ProviderClient) projectClients {
	t.Helper()
	opts := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	compute, err := openstack.NewComputeV2(provider, opts)
	require.NoError(t, err)
	network, err := openstack.NewNetworkV2(provider, opts)
	require.NoError(t, err)
	volume, err := openstack.NewBlockStorageV3(provider, opts)
	require.NoError(t, err)
	image, err := openstack.NewImageV2(provider, opts)
	require.NoError(t, err)
	return projectClients{bootClients: bootClients{compute: compute, network: network, volume: volume}, image: image}
}

func prepareSecondProjectBoot(t *testing.T, clients projectClients) (imageID, networkID string) {
	t.Helper()
	ctx := t.Context()
	image, err := images.Create(ctx, clients.image, images.CreateOpts{
		Name: "second image", ContainerFormat: "bare", DiskFormat: "qcow2",
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, imagedata.Upload(ctx, clients.image, image.ID, strings.NewReader(qcow2Text("second bytes"))).ExtractErr())
	network, err := networks.Create(ctx, clients.network, networks.CreateOpts{Name: "second-network"}).Extract()
	require.NoError(t, err)
	_, err = subnets.Create(ctx, clients.network, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.30.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	return image.ID, network.ID
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/objects/flavor.py#L277-L289
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/db/main/api.py#L1405-L1413
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/db/main/api.py#L1435-L1442
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/network/neutron.py#L424-L461
func TestGophercloudBootsServerInAnotherProject(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primaryProvider, secondProvider := authenticate(t, instance), authenticateSecond(t, instance)
	primary, second := newProjectClients(t, primaryProvider), newProjectClients(t, secondProvider)
	secondProjectID := routerProjectID(t, secondProvider)
	ctx := t.Context()
	imageID, networkID := prepareSecondProjectBoot(t, second)
	pages, err := flavors.ListDetail(second.compute, flavors.ListOpts{}).AllPages(ctx)
	require.NoError(t, err)
	listedFlavors, err := flavors.ExtractFlavors(pages)
	require.NoError(t, err)
	_, fixtureServerErr := servers.Get(ctx, second.compute, fixtureServerID).Extract()

	created, err := servers.Create(ctx, second.compute, servers.CreateOpts{
		Name: "second-web", ImageRef: imageID, FlavorRef: "1",
	}, nil).Extract()

	require.NoError(t, err)
	waitForServer(t, second.compute, created.ID, "ACTIVE")
	require.Len(t, listedFlavors, 10)
	assert.True(t, gophercloud.ResponseCodeIs(fixtureServerErr, http.StatusNotFound), "%v", fixtureServerErr)
	booted, err := servers.Get(ctx, second.compute, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, secondProjectID, booted.TenantID)
	attached := serverPorts(t, second.network, created.ID)
	require.Len(t, attached, 1)
	assert.Equal(t, secondProjectID, attached[0].TenantID)
	assert.Equal(t, networkID, attached[0].NetworkID)
	assert.Empty(t, serverPorts(t, primary.network, created.ID))
	_, crossErr := servers.Get(ctx, primary.compute, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(crossErr, http.StatusNotFound), "%v", crossErr)
	primaryListed := listComputeServers(t, primary.compute, "")
	require.Len(t, primaryListed, 1)
	assert.Equal(t, fixtureServerID, primaryListed[0].ID)
	secondListed := listComputeServers(t, second.compute, "")
	require.Len(t, secondListed, 1)
	assert.Equal(t, created.ID, secondListed[0].ID)

	volume, err := volumes.Create(ctx, second.volume, volumes.CreateOpts{Name: "second-data", Size: 1}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+volume.ID+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	attachment, err := volumeattach.Create(ctx, second.compute, created.ID, volumeattach.CreateOpts{
		VolumeID: volume.ID,
	}).Extract()
	_, crossAttachErr := volumeattach.Create(ctx, primary.compute, created.ID, volumeattach.CreateOpts{
		VolumeID: fixtureVolumeID,
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, volume.ID, attachment.VolumeID)
	assert.True(t, gophercloud.ResponseCodeIs(crossAttachErr, http.StatusNotFound), "%v", crossAttachErr)

	snapshotID, err := servers.CreateImage(ctx, second.compute, created.ID, servers.CreateImageOpts{
		Name: "second-snap",
	}).ExtractImageID()

	require.NoError(t, err)
	snapshot := waitForImage(t, second.image, snapshotID)
	assert.Equal(t, secondProjectID, snapshot.Owner)
	assert.Equal(t, images.ImageVisibilityPrivate, snapshot.Visibility)
	_, primarySnapshotErr := images.Get(ctx, primary.image, snapshotID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(primarySnapshotErr, http.StatusNotFound), "%v", primarySnapshotErr)

	primaryDeleteErr := servers.Delete(ctx, primary.compute, created.ID).ExtractErr()
	err = servers.Delete(ctx, second.compute, created.ID).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(primaryDeleteErr, http.StatusNotFound), "%v", primaryDeleteErr)
	require.NoError(t, err)
	assert.Empty(t, serverPorts(t, second.network, created.ID))
	detached, err := volumes.Get(ctx, second.volume, volume.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", detached.Status)
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/network/neutron.py#L424-L461
func TestGophercloudBootsServerWithoutNetworkInAnotherProject(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	second := newProjectClients(t, authenticateSecond(t, instance))
	ctx := t.Context()
	image, err := images.Create(ctx, second.image, images.CreateOpts{
		Name: "second image", ContainerFormat: "bare", DiskFormat: "qcow2",
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, imagedata.Upload(ctx, second.image, image.ID, strings.NewReader(qcow2Text("second bytes"))).ExtractErr())

	created, err := servers.Create(ctx, second.compute, servers.CreateOpts{
		Name: "isolated", ImageRef: image.ID, FlavorRef: "1",
	}, nil).Extract()

	require.NoError(t, err)
	waitForServer(t, second.compute, created.ID, "ACTIVE")
	booted, err := servers.Get(ctx, second.compute, created.ID).Extract()
	require.NoError(t, err)
	assert.Empty(t, booted.Addresses)
	assert.Empty(t, serverPorts(t, second.network, created.ID))
}

// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/api/openstack/common.py#L463-L471
// https://github.com/openstack/nova/blob/6c8054c4143b4f4821295d74c90f23cc473142a7/nova/db/main/api.py#L1435-L1442
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/servers.py#L1524-L1539
func TestNovaCrossProjectServerWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primaryProvider, secondProvider := authenticate(t, instance), authenticateSecond(t, instance)
	second := newProjectClients(t, secondProvider)
	imageID, _ := prepareSecondProjectBoot(t, second)
	secondProject := computePath + "/" + routerProjectID(t, secondProvider)
	primaryProject := computePath + "/" + routerProjectID(t, primaryProvider)
	secondAuth := map[string]string{"X-Auth-Token": secondProvider.Token()}
	primaryAuth := map[string]string{"X-Auth-Token": primaryProvider.Token()}
	status, _, body := request(t, instance, http.MethodPost, secondProject+"/servers",
		`{"server":{"name":"web","imageRef":"`+imageID+`","flavorRef":"1"}}`, secondAuth)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Server struct {
			ID string `json:"id"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	serverID := created.Server.ID
	waitForServer(t, second.compute, serverID, "ACTIVE")
	const missingID = "00000000-0000-4000-8000-000000000000"

	for name, tc := range map[string]struct {
		method, path, body string
	}{
		"show":           {http.MethodGet, "", ""},
		"update":         {http.MethodPut, "", `{"server":{"name":"taken"}}`},
		"delete":         {http.MethodDelete, "", ""},
		"stop":           {http.MethodPost, "/action", `{"os-stop":null}`},
		"metadata":       {http.MethodGet, "/metadata", ""},
		"console":        {http.MethodPost, "/action", `{"os-getConsoleOutput":{}}`},
		"snapshot":       {http.MethodPost, "/action", `{"createImage":{"name":"x"}}`},
		"interfaces":     {http.MethodGet, "/os-interface", ""},
		"volumes":        {http.MethodGet, "/os-volume_attachments", ""},
		"actions":        {http.MethodGet, "/os-instance-actions", ""},
		"securityGroups": {http.MethodGet, "/os-security-groups", ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, missingBody := request(t, instance, tc.method,
				primaryProject+"/servers/"+missingID+tc.path, tc.body, primaryAuth)

			status, headers, body := request(t, instance, tc.method,
				primaryProject+"/servers/"+serverID+tc.path, tc.body, primaryAuth)

			requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, body)
			assert.JSONEq(t,
				`{"itemNotFound":{"code":404,"message":"Instance `+serverID+` could not be found."}}`, string(body))
			if name != "stop" {
				assert.Equal(t, strings.ReplaceAll(string(missingBody), missingID, serverID), string(body))
			}
		})
	}
	status, _, body = request(t, instance, http.MethodGet, secondProject+"/servers/"+fixtureServerID, "", secondAuth)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, secondProject+"/servers/"+serverID, "", secondAuth)
	assert.Equal(t, http.StatusOK, status, "%s", body)
}
