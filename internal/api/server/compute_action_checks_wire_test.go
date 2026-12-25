package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3944-L3945
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L1352-L1354
func TestNovaRebuildChecksKernelAndRamdiskWire(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token := clients.compute.ProviderClient.Token()
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	rebuild := func() (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, "2.1", http.MethodPost, "/servers/"+serverID+"/action",
			`{"rebuild":{"imageRef":"`+fixtureImageID+`","name":"renamed"}}`)
	}

	addImageProperty(t, instance, token, "ramdisk_id", "7f1f2f5e-3c5b-4c0e-9a4e-0b1d2c3e4f50")
	status, headers, body := rebuild()

	requireNovaMessage(t, http.StatusBadRequest, "badRequest", "Cannot find image for rebuild", status, headers, body)
	status, _, body = computeVersionCall(t, instance, token, "2.1", http.MethodGet, "/servers/"+serverID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `"web"`, string(decodeComputeObject(t, body, "server")["name"]))

	addImageProperty(t, instance, token, "ramdisk_id", fixtureImageID)
	status, _, body = rebuild()

	assert.Equal(t, http.StatusAccepted, status, "%s", body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L1776-L1823
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4051-L4091
func TestNovaCreateAndRebuildCheckCPUPoliciesWire(t *testing.T) {
	const pinningRefusal = "Image property 'hw_cpu_policy' is not permitted to override " +
		"CPU pinning policy set against the flavor"
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	token, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	unpinned := bootImageServer(t, clients.compute, "unpinned", fixtureImageID)
	status, _, body := computeCall(t, instance, admin, http.MethodPost, "/flavors/1/os-extra_specs",
		`{"extra_specs":{"hw:cpu_policy":"shared"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	shared := bootImageServer(t, clients.compute, "shared", fixtureImageID)
	pinnedImage := uploadPropertyImage(t, instance, token,
		`{"name":"pinned","container_format":"bare","disk_format":"raw","hw_cpu_policy":"dedicated"}`)
	rebuild := `{"rebuild":{"imageRef":"` + pinnedImage + `"}}`

	status, headers, body := computeCall(t, instance, token, http.MethodPost, "/servers",
		`{"server":{"name":"pinned","flavorRef":"1","imageRef":"`+pinnedImage+`"}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", pinningRefusal, status, headers, body)

	status, headers, body = computeCall(t, instance, token, http.MethodPost, "/servers/"+shared+"/action", rebuild)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", pinningRefusal, status, headers, body)

	status, headers, body = computeCall(t, instance, token, http.MethodPost, "/servers/"+unpinned+"/action", rebuild)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"An instance's NUMA topology cannot be changed as part of a rebuild. "+
			"The image provided is invalid for this instance.", status, headers, body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/common.py#L480-L488
func TestNovaActionAndKeyPairNamesDropFinalNewlineWire(t *testing.T) {
	server := newBackupServer(t)
	action := func(body string) []byte {
		t.Helper()
		status, _, response := computeVersionCall(t, server.instance, server.member, "2.45",
			http.MethodPost, "/servers/"+server.id+"/action", body)
		require.Equal(t, http.StatusAccepted, status, "%s", response)
		return response
	}
	imageName := func(response []byte) any {
		t.Helper()
		var created struct {
			ImageID string `json:"image_id"`
		}
		require.NoError(t, json.Unmarshal(response, &created))
		status, image := server.image(t, created.ImageID)
		require.Equal(t, http.StatusOK, status)
		return image["name"]
	}

	assert.Equal(t, "snap", imageName(action(`{"createImage":{"name":"snap\n"}}`)))
	assert.Equal(t, "nightly", imageName(action(
		`{"createBackup":{"name":"nightly\n","backup_type":"daily","rotation":1}}`)))
	rebuilt := action(`{"rebuild":{"imageRef":"` + fixtureImageID + `","name":"renamed\n"}}`)
	assert.JSONEq(t, `"renamed"`, string(decodeComputeObject(t, rebuilt, "server")["name"]))

	status, _, body := computeCall(t, server.instance, server.member, http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"deploy\n"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `"deploy"`, string(decodeComputeObject(t, body, "keypair")["name"]))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4765-L4776
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4900-L4932
func TestNovaUnshelveToHostWithEmptyZoneWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	serverID := bootImageServer(t, clients.compute, "hosted", fixtureImageID)
	action := func(body string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, admin, "2.91", http.MethodPost, "/servers/"+serverID+"/action", body)
	}
	status, _, body := action(`{"shelve":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	waitForServer(t, clients.compute, serverID, "SHELVED_OFFLOADED")

	status, headers, body := action(`{"unshelve":{"availability_zone":"","host":"sandstack"}}`)
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		`Host "sandstack" is not in the availability zone "".`, status, headers, body)

	status, _, body = action(`{"unshelve":{"availability_zone":null,"host":"sandstack"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	waitForServer(t, clients.compute, serverID, "ACTIVE")
}
