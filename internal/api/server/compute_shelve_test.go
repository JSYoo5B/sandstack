package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func imagesNamed(t *testing.T, client *gophercloud.ServiceClient, name string) []images.Image {
	t.Helper()
	pages, err := images.List(client, images.ListOpts{Name: name}).AllPages(t.Context())
	require.NoError(t, err)
	found, err := images.ExtractImages(pages)
	require.NoError(t, err)
	return found
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/shelve.py#L38-L150
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4566-L4607
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L7239-L7393
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L7435-L7543
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L105-L110
func TestGophercloudShelvesAndUnshelvesServer(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	imageClient := newSnapshotImageClient(t, provider)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	portsBefore := serverPorts(t, clients.network, serverID)

	shelveErr := servers.Shelve(ctx, clients.compute, serverID).ExtractErr()

	require.NoError(t, shelveErr)
	waitForServer(t, clients.compute, serverID, "SHELVED_OFFLOADED")
	shelved, err := servers.Get(ctx, clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "shelved_offloaded", shelved.VmState)
	assert.Equal(t, servers.PowerState(servers.SHUTDOWN), shelved.PowerState)
	assert.Empty(t, shelved.TaskState)
	assert.NotEmpty(t, shelved.Addresses)
	portsShelved := serverPorts(t, clients.network, serverID)
	require.Len(t, portsShelved, len(portsBefore))
	assert.Equal(t, portsBefore[0].ID, portsShelved[0].ID)
	assert.Equal(t, "DOWN", portsShelved[0].Status)
	found := imagesNamed(t, imageClient, "web-shelved")
	require.Len(t, found, 1)
	image := found[0]
	assert.Equal(t, images.ImageStatusActive, image.Status)
	assert.Equal(t, images.ImageVisibilityPrivate, image.Visibility)
	assert.Equal(t, "snapshot", image.Properties["image_type"])
	assert.Equal(t, serverID, image.Properties["instance_uuid"])
	assert.Equal(t, fixtureImageID, image.Properties["base_image_ref"])
	offloadErr := servers.ShelveOffload(ctx, clients.compute, serverID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(offloadErr, http.StatusForbidden), "%v", offloadErr)

	unshelveErr := servers.Unshelve(ctx, clients.compute, serverID, servers.UnshelveOpts{}).ExtractErr()

	require.NoError(t, unshelveErr)
	waitForServer(t, clients.compute, serverID, "ACTIVE")
	unshelved, err := servers.Get(ctx, clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "active", unshelved.VmState)
	assert.Equal(t, servers.PowerState(servers.RUNNING), unshelved.PowerState)
	assert.Equal(t, fixtureImageID, unshelved.Image["id"])
	assert.Empty(t, imagesNamed(t, imageClient, "web-shelved"))
	pages, err := instanceactions.List(clients.compute, serverID, nil).AllPages(ctx)
	require.NoError(t, err)
	actions, err := instanceactions.ExtractInstanceActions(pages)
	require.NoError(t, err)
	require.Len(t, actions, 3)
	assert.Equal(t, "unshelve", actions[0].Action)
	assert.Equal(t, "shelve", actions[1].Action)
}

// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4592-L4607
// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L2545-L2563
func TestGophercloudShelvesVolumeBackedServer(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	imageClient := newSnapshotImageClient(t, provider)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	rootID := createBootableVolume(t, instance, clients.volume)
	created, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "db", FlavorRef: "1",
		BlockDevice: []servers.BlockDevice{{
			SourceType: servers.SourceVolume, DestinationType: servers.DestinationVolume, UUID: rootID,
			BootIndex: 0, DeleteOnTermination: false,
		}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")

	shelveErr := servers.Shelve(ctx, clients.compute, created.ID).ExtractErr()

	require.NoError(t, shelveErr)
	waitForServer(t, clients.compute, created.ID, "SHELVED_OFFLOADED")
	assert.Empty(t, imagesNamed(t, imageClient, "db-shelved"))
	shelved, err := servers.Get(ctx, clients.compute, created.ID).Extract()
	require.NoError(t, err)
	require.Len(t, shelved.AttachedVolumes, 1)
	assert.Equal(t, rootID, shelved.AttachedVolumes[0].ID)
	root, err := volumes.Get(ctx, clients.volume, rootID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "reserved", root.Status)

	require.NoError(t, servers.Delete(ctx, clients.compute, created.ID).ExtractErr())

	root, err = volumes.Get(ctx, clients.volume, rootID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", root.Status)
}

func TestNovaShelveWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	clients := newBootClients(t, instance)
	imageClient := newSnapshotImageClient(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	action := func(body string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodPost, computePath+"/servers/"+serverID+"/action", body, auth)
	}
	detail := func() map[string]any {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, computePath+"/servers/"+serverID, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			Server map[string]any `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response.Server
	}
	faultMessage := func(kind string, body []byte) string {
		t.Helper()
		var faults map[string]struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(body, &faults))
		return faults[kind].Message
	}

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/shelve.py#L45-L46
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/shelve.py#L75-L76
	for _, body := range []string{`{"shelve":null}`, `{"shelveOffload":null}`, `{"unshelve":null}`} {
		status, headers, response := request(t, instance, http.MethodPost,
			computePath+"/servers/00000000-0000-4000-8000-000000000000/action", body, auth)
		requireNovaFault(t, http.StatusNotFound, "itemNotFound", status, headers, response)
	}

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4729-L4733
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/common.py#L330-L346
	status, headers, body := action(`{"unshelve":null}`)
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Equal(t, "Cannot 'unshelve' instance "+serverID+" while it is in vm_state active",
		faultMessage("conflictingRequest", body))

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/policies/shelve.py#L59-L68
	status, headers, body = action(`{"shelveOffload":null}`)
	requireNovaFault(t, http.StatusForbidden, "forbidden", status, headers, body)
	assert.Equal(t, "Policy doesn't allow os_compute_api:os-shelve:shelve_offload to be performed.",
		faultMessage("forbidden", body))

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L247-L253
	require.Equal(t, http.StatusAccepted, responseStatus(action(`{"lock":null}`)))
	status, headers, body = action(`{"shelve":null}`)
	requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
	assert.Equal(t, "Instance "+serverID+" is locked", faultMessage("conflictingRequest", body))
	require.Equal(t, http.StatusAccepted, responseStatus(action(`{"unlock":null}`)))

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/schemas/shelve.py#L17-L25
	status, headers, body = action(`{"shelve":{"ignored":true}}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	shelved := detail()
	assert.Equal(t, "SHELVED_OFFLOADED", shelved["status"])
	assert.Equal(t, "shelved_offloaded", shelved["OS-EXT-STS:vm_state"])
	assert.Equal(t, float64(4), shelved["OS-EXT-STS:power_state"])
	assert.Nil(t, shelved["OS-EXT-STS:task_state"])
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/manager.py#L748-L766
	assert.Equal(t, "", shelved["OS-EXT-AZ:availability_zone"])
	requestID := headers.Get("X-Openstack-Request-Id")
	status, _, body = request(t, instance, http.MethodGet,
		computePath+"/servers/"+serverID+"/os-instance-actions/"+requestID, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"action":"shelve"`)
	require.Len(t, imagesNamed(t, imageClient, "web-shelved"), 1)
	status, _, body = request(t, instance, http.MethodGet, computePath+"/servers/detail?status=SHELVED_OFFLOADED",
		"", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), serverID)

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4566-L4573
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4609-L4612
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L4308-L4310
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L5040-L5044
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/console_output.py#L61-L62
	for _, tt := range []struct {
		body    string
		message string
	}{
		{
			body:    `{"shelve":null}`,
			message: "Cannot 'shelve' instance " + serverID + " while it is in vm_state shelved_offloaded",
		},
		{
			body:    `{"resize":{"flavorRef":"2"}}`,
			message: "Cannot 'resize' instance " + serverID + " while it is in vm_state shelved_offloaded",
		},
		{
			body:    `{"createImage":{"name":"snap"}}`,
			message: "Cannot 'createImage' instance " + serverID + " while it is in vm_state shelved_offloaded",
		},
		{body: `{"os-getConsoleOutput":{}}`, message: "Instance " + serverID + " is not ready"},
		{body: `{"os-start":null}`},
		{body: `{"reboot":{"type":"HARD"}}`},
	} {
		status, headers, body := action(tt.body)
		requireNovaFault(t, http.StatusConflict, "conflictingRequest", status, headers, body)
		if tt.message != "" {
			assert.Equal(t, tt.message, faultMessage("conflictingRequest", body))
		}
	}

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/shelve.py#L92-L127
	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/api/openstack/compute/schemas/shelve.py#L37-L44
	status, headers, body = action(`{"unshelve":{"availability_zone":"elsewhere"}}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	unshelved := detail()
	assert.Equal(t, "ACTIVE", unshelved["status"])
	assert.Equal(t, "nova", unshelved["OS-EXT-AZ:availability_zone"])
	assert.Empty(t, imagesNamed(t, imageClient, "web-shelved"))
	requestID = headers.Get("X-Openstack-Request-Id")
	status, _, body = request(t, instance, http.MethodGet,
		computePath+"/servers/"+serverID+"/os-instance-actions/"+requestID, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"action":"unshelve"`)

	// https://github.com/openstack/nova/blob/20e4cd8ba54b624cddadc720573483972b8ff528/nova/compute/api.py#L2545-L2563
	require.Equal(t, http.StatusAccepted, responseStatus(action(`{"shelve":null}`)))
	require.Len(t, imagesNamed(t, imageClient, "web-shelved"), 1)

	status, _, body = request(t, instance, http.MethodDelete, computePath+"/servers/"+serverID, "", auth)

	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, imagesNamed(t, imageClient, "web-shelved"))
}
