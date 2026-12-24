package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (c placementCaller) held(consumer string) map[string]int {
	c.t.Helper()
	var document struct {
		Allocations map[string]struct {
			Resources map[string]int `json:"resources"`
		} `json:"allocations"`
	}
	body := c.must(http.StatusOK, http.MethodGet, "1.39", "/allocations/"+consumer, "")
	require.NoError(c.t, json.Unmarshal(body, &document))
	return document.Allocations[hypervisorUUID].Resources
}

// hostConsumers maps every consumer on the compute host to what it holds. It
// leaves out the server that every sandbox starts with.
func (c placementCaller) hostConsumers() map[string]map[string]int {
	c.t.Helper()
	var document struct {
		Allocations map[string]struct {
			Resources map[string]int `json:"resources"`
		} `json:"allocations"`
	}
	body := c.must(http.StatusOK, http.MethodGet, "1.39", "/resource_providers/"+hypervisorUUID+"/allocations", "")
	require.NoError(c.t, json.Unmarshal(body, &document))
	consumers := map[string]map[string]int{}
	for uuid, allocation := range document.Allocations {
		consumers[uuid] = allocation.Resources
	}
	require.Contains(c.t, consumers, fixtureServerID)
	delete(consumers, fixtureServerID)
	return consumers
}

func TestPlacementListsTheComputeHostWire(t *testing.T) {
	caller := newPlacementCaller(t)
	path := "/resource_providers/" + hypervisorUUID

	provider := caller.must(http.StatusOK, http.MethodGet, "1.39", path, "")
	inventories := caller.must(http.StatusOK, http.MethodGet, "1.39", path+"/inventories", "")
	enabled := caller.must(http.StatusOK, http.MethodGet, "1.39", path+"/traits", "")

	assert.Contains(t, string(provider), `"name":"sandstack"`)
	var document struct {
		Inventories json.RawMessage `json:"inventories"`
	}
	require.NoError(t, json.Unmarshal(inventories, &document))
	assert.JSONEq(t, `{"VCPU":{"total":1000,"reserved":0,"min_unit":1,"max_unit":1000,"step_size":1,`+
		`"allocation_ratio":4.0},"MEMORY_MB":{"total":800000,"reserved":512,"min_unit":1,"max_unit":800000,`+
		`"step_size":1,"allocation_ratio":1.0},"DISK_GB":{"total":600000,"reserved":0,"min_unit":1,`+
		`"max_unit":600000,"step_size":1,"allocation_ratio":1.0}}`, string(document.Inventories))
	assert.Contains(t, string(enabled), "COMPUTE_NODE")
	assert.NotContains(t, string(enabled), "COMPUTE_STATUS_DISABLED")
}

func TestPlacementFollowsServersWire(t *testing.T) {
	caller := newPlacementCaller(t)
	clients := newBootClients(t, caller.instance)
	ctx := t.Context()
	prepareBootNetwork(t, clients.network)
	tiny := map[string]int{"VCPU": 1, "MEMORY_MB": 512, "DISK_GB": 1}
	small := map[string]int{"VCPU": 1, "MEMORY_MB": 2048, "DISK_GB": 20}

	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	assert.Equal(t, tiny, caller.held(serverID))
	created := caller.must(http.StatusOK, http.MethodGet, "1.38", "/allocations/"+serverID, "")
	assert.Contains(t, string(created), `"consumer_type":"unknown"`)

	require.NoError(t, servers.Resize(ctx, clients.compute, serverID, servers.ResizeOpts{FlavorRef: "2"}).ExtractErr())
	waitForServer(t, clients.compute, serverID, "VERIFY_RESIZE")
	resizing := caller.hostConsumers()
	assert.Equal(t, small, resizing[serverID])
	require.Len(t, resizing, 2)
	delete(resizing, serverID)
	for migration, held := range resizing {
		assert.Equal(t, tiny, held)
		moved := caller.must(http.StatusOK, http.MethodGet, "1.38", "/allocations/"+migration, "")
		assert.Contains(t, string(moved), `"consumer_type":"COMPUTE_MIGRATION"`)
	}

	require.NoError(t, servers.RevertResize(ctx, clients.compute, serverID).ExtractErr())
	waitForServer(t, clients.compute, serverID, "ACTIVE")
	assert.Equal(t, map[string]map[string]int{serverID: tiny}, caller.hostConsumers())
	reverted := caller.must(http.StatusOK, http.MethodGet, "1.38", "/allocations/"+serverID, "")
	assert.Contains(t, string(reverted), `"consumer_type":"COMPUTE_INSTANCE"`)

	require.NoError(t, servers.Resize(ctx, clients.compute, serverID, servers.ResizeOpts{FlavorRef: "2"}).ExtractErr())
	waitForServer(t, clients.compute, serverID, "VERIFY_RESIZE")
	require.NoError(t, servers.ConfirmResize(ctx, clients.compute, serverID).ExtractErr())
	waitForServer(t, clients.compute, serverID, "ACTIVE")
	assert.Equal(t, map[string]map[string]int{serverID: small}, caller.hostConsumers())

	require.NoError(t, servers.Shelve(ctx, clients.compute, serverID).ExtractErr())
	waitForServer(t, clients.compute, serverID, "SHELVED_OFFLOADED")
	assert.Empty(t, caller.hostConsumers())

	require.NoError(t, servers.Unshelve(ctx, clients.compute, serverID, servers.UnshelveOpts{}).ExtractErr())
	waitForServer(t, clients.compute, serverID, "ACTIVE")
	assert.Equal(t, small, caller.held(serverID))

	require.NoError(t, servers.Delete(ctx, clients.compute, serverID).ExtractErr())
	assert.Empty(t, caller.held(serverID))
}

func TestPlacementFollowsTheComputeServiceWire(t *testing.T) {
	caller := newPlacementCaller(t)
	const service = "/os-services/8a4b6c2d-9e1f-4a3b-b5c7-d8e9f0a1b2c3"
	host := "/resource_providers/" + hypervisorUUID

	disabledStatus, _, disabled := computeVersionCall(t, caller.instance, caller.token, "2.53",
		http.MethodPut, service, `{"status":"disabled"}`)
	traits := caller.must(http.StatusOK, http.MethodGet, "1.39", host+"/traits", "")
	candidates := caller.must(http.StatusOK, http.MethodGet, "1.39",
		"/allocation_candidates?resources=VCPU:1&required=!COMPUTE_STATUS_DISABLED", "")
	resetStatus, _, _ := request(t, caller.instance, http.MethodPost, "/_sandstack/reset", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	caller.token = placementAdmin(t, caller.instance).Token()
	restored := caller.must(http.StatusOK, http.MethodGet, "1.39", host+"/traits", "")

	require.Equal(t, http.StatusOK, disabledStatus, "%s", disabled)
	assert.Contains(t, string(traits), "COMPUTE_STATUS_DISABLED")
	assert.JSONEq(t, `{"allocation_requests":[],"provider_summaries":{}}`, string(candidates))
	assert.Equal(t, http.StatusNoContent, resetStatus)
	assert.NotContains(t, string(restored), "COMPUTE_STATUS_DISABLED")
}
