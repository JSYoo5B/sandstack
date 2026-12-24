package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7402-L7535
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/neutron.py#L3773-L3897
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/plugins/ml2/plugin.py#L1968-L1971
func TestNovaUnshelveFailsOnPortWithoutActiveBindingWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	resources := createFloatingIPResources(t, authenticate(t, f.instance))
	clients := newBootClients(t, f.instance)
	_, projectID := primaryComputeToken(t, f.instance)
	admin := computeRoleToken(t, f.instance, projectID, "admin")
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{Port: resources.portID}, {UUID: resources.networkID}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	volumeID := createBootableVolume(t, f.instance, clients.volume)
	_, err = volumeattach.Create(t.Context(), clients.compute, created.ID,
		volumeattach.CreateOpts{VolumeID: volumeID}).Extract()
	require.NoError(t, err)
	volumeStatus := func() string {
		t.Helper()
		shown, err := volumes.Get(t.Context(), clients.volume, volumeID).Extract()
		require.NoError(t, err)
		return shown.Status
	}
	otherID := otherServerPort(t, f, created.ID, resources.portID)
	broken, other := portsPath+"/"+resources.portID, portsPath+"/"+otherID
	act := func(body string) string {
		t.Helper()
		status, headers, response := computeVersionCall(t, f.instance, admin, "2.84",
			http.MethodPost, "/servers/"+created.ID+"/action", body)
		require.Equal(t, http.StatusAccepted, status, "%s", response)
		return headers.Get("X-Openstack-Request-Id")
	}
	state := func() string {
		t.Helper()
		server, err := servers.Get(t.Context(), clients.compute, created.ID).Extract()
		require.NoError(t, err)
		return server.Status
	}
	status, data := f.send(t, http.MethodDelete, broken+"/bindings/sandstack", "", f.service)
	require.Equal(t, http.StatusNoContent, status, data)
	before := f.attributes(t, broken)

	act(`{"shelve":null}`)

	require.Equal(t, "SHELVED_OFFLOADED", state())
	assert.Equal(t, before, f.attributes(t, broken))
	assert.Empty(t, f.attributes(t, other)["binding:host_id"])

	requestID := act(`{"unshelve":null}`)

	assert.Equal(t, "SHELVED_OFFLOADED", state())
	assert.Equal(t, before, f.attributes(t, broken))
	boundHost := ""
	if otherID < resources.portID {
		boundHost = "sandstack"
	}
	assert.Equal(t, boundHost, f.attributes(t, other)["binding:host_id"])
	action, events := actionEvents(t, f.instance, admin, "2.84", created.ID, requestID)
	assert.Equal(t, "Error", action["message"])
	failed := 0
	for _, event := range events {
		if event["result"] == "Error" {
			failed++
			assert.Equal(t, "compute_unshelve_instance", event["event"])
			assert.Equal(t, "PortNotFoundClient", event["details"])
		}
	}
	assert.Equal(t, 1, failed)
	assert.Equal(t, "reserved", volumeStatus())

	status, data = f.send(t, http.MethodPost, broken+"/bindings", `{"binding":{"host":"sandstack"}}`, f.service)
	require.Equal(t, http.StatusCreated, status, data)
	act(`{"unshelve":null}`)

	assert.Equal(t, "ACTIVE", state())
	assert.Equal(t, "in-use", volumeStatus())
	assert.Equal(t, "sandstack", f.attributes(t, broken)["binding:host_id"])
	assert.Equal(t, "sandstack", f.attributes(t, other)["binding:host_id"])
}

func otherServerPort(t *testing.T, f portBindingsFixture, serverID, portID string) string {
	t.Helper()
	_, _, body := computeCall(t, f.instance, f.member, http.MethodGet, "/servers/"+serverID+"/os-interface", "")
	var shown struct {
		Interfaces []struct {
			PortID string `json:"port_id"`
		} `json:"interfaceAttachments"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	require.Len(t, shown.Interfaces, 2)
	if shown.Interfaces[0].PortID != portID {
		return shown.Interfaces[0].PortID
	}
	return shown.Interfaces[1].PortID
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L7430-L7535
func TestNovaFailedUnshelveClearsDiskConfigWire(t *testing.T) {
	f := newPortBindingsFixture(t)
	resources := createFloatingIPResources(t, authenticate(t, f.instance))
	clients := newBootClients(t, f.instance)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "1", DiskConfig: servers.Auto,
		Networks: []servers.Network{{Port: resources.portID}},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	shown := func() *servers.Server {
		t.Helper()
		server, err := servers.Get(t.Context(), clients.compute, created.ID).Extract()
		require.NoError(t, err)
		return server
	}
	status, data := f.send(t, http.MethodDelete, portsPath+"/"+resources.portID+"/bindings/sandstack", "", f.service)
	require.Equal(t, http.StatusNoContent, status, data)
	require.NoError(t, servers.Shelve(t.Context(), clients.compute, created.ID).ExtractErr())
	require.Equal(t, servers.Auto, shown().DiskConfig)

	require.NoError(t, servers.Unshelve(t.Context(), clients.compute, created.ID, servers.UnshelveOpts{}).ExtractErr())

	assert.Equal(t, "SHELVED_OFFLOADED", shown().Status)
	assert.Equal(t, servers.Manual, shown().DiskConfig)
}
