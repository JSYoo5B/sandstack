package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func addImageProperty(t *testing.T, instance *httptest.Server, token, name, value string) {
	t.Helper()
	status, _, body := request(t, instance, http.MethodPatch, imagesPath+"/"+fixtureImageID,
		fmt.Sprintf(`[{"op":"add","path":"/%s","value":%q}]`, name, value),
		map[string]string{
			"X-Auth-Token": token, "Content-Type": "application/openstack-images-v2.1-json-patch",
		})
	require.Equal(t, http.StatusOK, status, "%s", body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L683-L705
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L1762-L1763
func TestNovaServerCreateFollowsImageDiskConfigWire(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	create := func(fields string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, "2.1", http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"1",`+fields+`}}`)
	}
	fromImage := `"imageRef":"` + fixtureImageID + `"`
	throughVolume := `"block_device_mapping_v2":[{"boot_index":0,"source_type":"image","uuid":"` + fixtureImageID +
		`","destination_type":"volume","volume_size":1}]`

	addImageProperty(t, instance, token, "auto_disk_config", " Disabled ")

	for _, fields := range []string{
		fromImage,
		fromImage + `,"security_groups":[{"name":"missing"}]`,
		throughVolume,
	} {
		status, headers, body := create(fields + `,"OS-DCF:diskConfig":"AUTO"`)
		requireNovaMessage(t, http.StatusBadRequest, "badRequest",
			"Requested image "+fixtureImageID+" has automatic disk resize disabled.", status, headers, body)
	}

	volumeID := createBootableVolume(t, instance, clients.volume)
	fromVolume := `"block_device_mapping_v2":[{"boot_index":0,"source_type":"volume","uuid":"` + volumeID +
		`","destination_type":"volume"}]`
	status, headers, body := create(fromVolume + `,"OS-DCF:diskConfig":"AUTO"`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Requested image None has automatic disk resize disabled.", status, headers, body)

	for _, test := range []struct{ property, requested, want string }{
		{"disabled", "", "MANUAL"},
		{"disabled", "MANUAL", "MANUAL"},
		{"yes", "", "AUTO"},
		{"yes", "MANUAL", "MANUAL"},
		{"AUTO", "", "MANUAL"},
		{"AUTO", "AUTO", "AUTO"},
	} {
		addImageProperty(t, instance, token, "auto_disk_config", test.property)
		fields := fromImage
		if test.requested != "" {
			fields += `,"OS-DCF:diskConfig":"` + test.requested + `"`
		}

		status, _, body := create(fields)

		require.Equal(t, http.StatusAccepted, status, "%s", body)
		var created struct {
			Server map[string]json.RawMessage `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		assert.Equal(t, `"`+test.want+`"`, string(created.Server["OS-DCF:diskConfig"]), "%+v", test)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L683-L705
func TestGophercloudServerCreateInheritsImageDiskConfig(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	addImageProperty(t, instance, clients.compute.ProviderClient.Token(), "auto_disk_config", "true")

	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)

	got, err := servers.Get(t.Context(), clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, servers.Auto, got.DiskConfig)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L608-L651
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L837-L839
func TestNovaServerCreateFollowsImageKernelWire(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	upload := func(name string) string {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPost, imagesPath, `{"name":"`+name+`"}`,
			map[string]string{"X-Auth-Token": token, "Content-Type": "application/json"})
		require.Equal(t, http.StatusCreated, status, "%s", body)
		var image struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(body, &image))
		return image.ID
	}
	kernelID, ramdiskID := upload("kernel"), upload("ramdisk")
	addImageProperty(t, instance, token, "kernel_id", kernelID)
	addImageProperty(t, instance, token, "ramdisk_id", ramdiskID)

	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)

	status, _, body := computeVersionCall(t, instance, admin, "2.3", http.MethodGet, "/servers/"+serverID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		Server map[string]any `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	assert.Equal(t, kernelID, shown.Server["OS-EXT-SRV-ATTR:kernel_id"])
	assert.Equal(t, ramdiskID, shown.Server["OS-EXT-SRV-ATTR:ramdisk_id"])

	status, _, body = computeVersionCall(t, instance, admin, "2.1", http.MethodGet,
		"/servers?kernel_id="+kernelID+"&ramdisk_id="+ramdiskID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	listed := decodeComputeList(t, body, "servers")
	require.Len(t, listed, 1)
	assert.Equal(t, `"`+serverID+`"`, string(listed[0]["id"]))

	status, _, body = request(t, instance, http.MethodDelete, imagesPath+"/"+ramdiskID, "",
		map[string]string{"X-Auth-Token": token})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, headers, body := computeVersionCall(t, instance, token, "2.1", http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"1","imageRef":"`+fixtureImageID+`","key_name":"missing"}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Can not find requested image", status, headers, body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L2692-L2705
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L1788-L1789
func TestNovaServerCreatePortQuotaOrderWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token, projectID := primaryComputeToken(t, instance)
	bootImageServer(t, clients.compute, "first", fixtureImageID)
	bootImageServer(t, clients.compute, "second", fixtureImageID)
	admin := issueAdminToken(t, instance, "").ID
	limitPorts := func(limit int) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, "/network/v2.0/quotas/"+projectID,
			fmt.Sprintf(`{"quota":{"port":%d,"force":true}}`, limit),
			map[string]string{"X-Auth-Token": admin, "Content-Type": "application/json"})
		require.Equal(t, http.StatusOK, status, "%s", body)
	}
	create := func(fields string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, "2.1", http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"1","imageRef":"`+fixtureImageID+`"`+fields+`}}`)
	}

	limitPorts(2)
	status, headers, body := create("")
	requireNovaMessage(t, http.StatusForbidden, "forbidden",
		"Maximum number of ports exceeded", status, headers, body)
	status, headers, body = create(`,"key_name":"missing"`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid key_name provided.", status, headers, body)

	limitPorts(1)
	status, headers, body = create(`,"key_name":"missing"`)
	requireNovaMessage(t, http.StatusForbidden, "forbidden",
		"The number of defined ports: 2 is over the limit: 1", status, headers, body)
}
