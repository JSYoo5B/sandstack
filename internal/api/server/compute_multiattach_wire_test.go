package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createMultiattachVolume(
	t *testing.T, instance *httptest.Server, client *gophercloud.ServiceClient,
) string {
	t.Helper()
	admin := issueAdminToken(t, instance, "")
	require.NotNil(t, admin.Project)
	status, _, body := request(t, instance, http.MethodPost, volumePath+"/"+admin.Project.ID+"/types",
		`{"volume_type":{"name":"shared","extra_specs":{"multiattach":"<is> True"}}}`,
		map[string]string{"X-Auth-Token": admin.ID})
	require.Equal(t, http.StatusOK, status, "%s", body)
	volume, err := volumes.Create(t.Context(), client,
		volumes.CreateOpts{Name: "shared", Size: 1, VolumeType: "shared"}, nil).Extract()
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+volume.ID+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	return volume.ID
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5260-L5394
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1663-L1667
func TestComputeMultiattachVolumeWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	volumeID := createMultiattachVolume(t, instance, clients.volume)
	first := bootImageServer(t, clients.compute, "first", fixtureImageID)
	second := bootImageServer(t, clients.compute, "second", fixtureImageID)
	attachments := func(serverID string) string {
		return "/servers/" + serverID + "/os-volume_attachments"
	}
	body := `{"volumeAttachment":{"volumeId":"` + volumeID + `","delete_on_termination":true}}`

	oldStatus, oldHeaders, old := computeVersionCall(t, instance, token, "2.59", http.MethodPost,
		attachments(first), `{"volumeAttachment":{"volumeId":"`+volumeID+`"}}`)
	firstStatus, _, firstBody := computeVersionCall(t, instance, token, "2.79", http.MethodPost,
		attachments(first), body)
	againStatus, againHeaders, again := computeVersionCall(t, instance, token, "2.79", http.MethodPost,
		attachments(first), body)
	secondStatus, _, secondBody := computeVersionCall(t, instance, token, "2.79", http.MethodPost,
		attachments(second), body)
	both, err := volumes.Get(t.Context(), clients.volume, volumeID).Extract()
	require.NoError(t, err)
	boot := `{"server":{"name":"third","flavorRef":"1","imageRef":"` + fixtureImageID + `",` +
		`"networks":"none","block_device_mapping_v2":[` +
		`{"boot_index":0,"uuid":"` + fixtureImageID + `","source_type":"image","destination_type":"local"},` +
		`{"boot_index":-1,"uuid":"` + volumeID + `","source_type":"volume","destination_type":"volume"}]}}`
	oldBootStatus, oldBootHeaders, oldBoot := computeVersionCall(t, instance, token, "2.59", http.MethodPost,
		"/servers", boot)
	bootStatus, _, booted := computeVersionCall(t, instance, token, "2.60", http.MethodPost, "/servers", boot)
	waitForServer(t, clients.compute, string(decodeComputeObject(t, booted, "server")["id"][1:37]), "ACTIVE")
	shared, err := volumes.Get(t.Context(), clients.volume, volumeID).Extract()
	require.NoError(t, err)
	require.NoError(t, servers.Delete(t.Context(), clients.compute,
		string(decodeComputeObject(t, booted, "server")["id"][1:37])).ExtractErr())
	require.NoError(t, servers.Delete(t.Context(), clients.compute, first).ExtractErr())
	kept, err := volumes.Get(t.Context(), clients.volume, volumeID).Extract()
	require.NoError(t, err)
	require.NoError(t, servers.Delete(t.Context(), clients.compute, second).ExtractErr())
	_, goneErr := volumes.Get(t.Context(), clients.volume, volumeID).Extract()

	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Multiattach volumes are only supported starting with compute API version 2.60.",
		oldStatus, oldHeaders, old)
	require.Equal(t, http.StatusOK, firstStatus, "%s", firstBody)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid volume: volume "+volumeID+" already attached", againStatus, againHeaders, again)
	require.Equal(t, http.StatusOK, secondStatus, "%s", secondBody)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Multiattach volumes are only supported starting with compute API version 2.60.",
		oldBootStatus, oldBootHeaders, oldBoot)
	assert.Equal(t, http.StatusAccepted, bootStatus, "%s", booted)
	assert.True(t, both.Multiattach)
	assert.Equal(t, "in-use", both.Status)
	assert.Len(t, both.Attachments, 2)
	assert.Len(t, shared.Attachments, 3)
	assert.Equal(t, "in-use", kept.Status)
	assert.Len(t, kept.Attachments, 1)
	assert.True(t, gophercloud.ResponseCodeIs(goneErr, http.StatusNotFound), "%v", goneErr)
}
