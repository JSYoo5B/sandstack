package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (c placementCaller) candidates(query string) int {
	c.t.Helper()
	var document struct {
		Requests  []json.RawMessage          `json:"allocation_requests"`
		Summaries map[string]json.RawMessage `json:"provider_summaries"`
	}
	body := c.must(http.StatusOK, http.MethodGet, "1.39", "/allocation_candidates?"+query, "")
	require.NoError(c.t, json.Unmarshal(body, &document))
	require.Equal(c.t, len(document.Requests) == 0, len(document.Summaries) == 0)
	return len(document.Requests)
}

// seedDevices adds a root provider with children that have one VGPU each.
func (c placementCaller) seedDevices(count int) {
	c.t.Helper()
	c.must(http.StatusOK, http.MethodPost, "1.39", "/resource_providers",
		`{"name":"root","uuid":"`+placementRoot+`"}`)
	for i := range count {
		uuid := fmt.Sprintf("44444444-4444-4444-8444-%012d", i)
		c.must(http.StatusOK, http.MethodPost, "1.39", "/resource_providers",
			`{"name":"device-`+uuid+`","uuid":"`+uuid+`","parent_provider_uuid":"`+placementRoot+`"}`)
		c.must(http.StatusOK, http.MethodPut, "1.39", "/resource_providers/"+uuid+"/inventories",
			`{"resource_provider_generation":0,"inventories":{"VGPU":{"total":1}}}`)
	}
}

func deviceGroups(count int, policy string) string {
	groups := make([]string, count)
	for i := range groups {
		groups[i] = fmt.Sprintf("resources%d=VGPU:1", i+1)
	}
	return strings.Join(groups, "&") + "&group_policy=" + policy
}

// Without a bound these searches visit millions of combinations while every
// other request waits for the report of Compute.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/allocation_candidate.py#L794-L844
func TestPlacementBoundsWideCandidateSearchesWire(t *testing.T) {
	caller := newPlacementCaller(t)
	caller.seedDevices(12)

	impossible := caller.candidates(deviceGroups(13, "none"))
	limited := caller.candidates(deviceGroups(11, "isolate") + "&limit=5")
	complete := caller.candidates(deviceGroups(2, "isolate"))

	assert.Zero(t, impossible)
	assert.Equal(t, 5, limited)
	assert.Equal(t, 12*11, complete)
}

// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/research_context.py#L603-L613
func TestPlacementGroupsWithoutResourcesNeedARequiredFilterWire(t *testing.T) {
	caller := newPlacementCaller(t)
	caller.seedDevices(1)
	caller.must(http.StatusOK, http.MethodPut, "1.39", "/resource_providers/"+placementRoot+"/traits",
		`{"resource_provider_generation":0,"traits":["HW_NUMA_ROOT"]}`)
	const query = "resources_DEV=VGPU:1&same_subtree=_ROOT,_DEV&group_policy=none&"

	required := caller.candidates(query + "required_ROOT=HW_NUMA_ROOT")
	otherTree := caller.candidates(query + "required_ROOT=HW_NUMA_ROOT&in_tree_ROOT=" + hypervisorUUID)
	forbidden := caller.candidates(query + "required_ROOT=!HW_CPU_X86_AVX2")
	inTree := caller.candidates(query + "in_tree_ROOT=" + placementRoot)

	assert.Equal(t, 1, required)
	assert.Equal(t, 1, otherTree)
	assert.Zero(t, forbidden)
	assert.Zero(t, inTree)
}
