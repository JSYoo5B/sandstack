package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Placement lists classes and traits in the order of its tables, where the
// standard names come before the custom ones.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/resource_provider.py#L61-L86
func TestPlacementListsStandardNamesFirstWire(t *testing.T) {
	caller := newPlacementCaller(t)
	provider := "/resource_providers/" + placementRoot
	caller.must(http.StatusCreated, http.MethodPost, "", "/resource_providers",
		`{"name":"root","uuid":"`+placementRoot+`"}`)
	for _, name := range []string{"/resource_classes/CUSTOM_GOLD", "/traits/CUSTOM_FAST"} {
		caller.must(http.StatusCreated, http.MethodPut, "1.7", name, "")
	}
	for _, class := range []string{"CUSTOM_GOLD", "DISK_GB", "VCPU"} {
		caller.must(http.StatusCreated, http.MethodPost, "", provider+"/inventories",
			`{"resource_class":"`+class+`","total":4}`)
	}
	caller.must(http.StatusOK, http.MethodPut, "1.6", provider+"/traits",
		`{"resource_provider_generation":3,"traits":["CUSTOM_FAST","HW_NUMA_ROOT"]}`)
	caller.must(http.StatusNoContent, http.MethodPut, "1.12", "/allocations/"+placementOwner,
		placementHold("1.12", `{"CUSTOM_GOLD":1,"DISK_GB":1,"VCPU":1}`, ""))

	inUse, _ := caller.refusal(http.StatusConflict, http.MethodDelete, "1.5", provider+"/inventories", "")
	candidates := caller.must(http.StatusOK, http.MethodGet, "1.17",
		"/allocation_candidates?resources=CUSTOM_GOLD:1", "")

	assert.Contains(t, inUse, "Inventory for 'VCPU, DISK_GB, CUSTOM_GOLD' on resource provider")
	var found struct {
		Summaries map[string]struct {
			Traits []string `json:"traits"`
		} `json:"provider_summaries"`
	}
	require.NoError(t, json.Unmarshal(candidates, &found))
	assert.Equal(t, []string{"HW_NUMA_ROOT", "CUSTOM_FAST"}, found.Summaries[placementRoot].Traits)
}

// Placement reads allocations in the order in which they were written.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/handlers/allocation.py#L58-L116
func TestPlacementKeepsTheOrderOfAllocationsWire(t *testing.T) {
	const second = "0f000000-0000-4000-8000-000000000001"
	caller := newPlacementCaller(t)
	for _, provider := range []string{placementRoot, second} {
		caller.must(http.StatusCreated, http.MethodPost, "", "/resource_providers",
			`{"name":"`+provider+`","uuid":"`+provider+`"}`)
		for _, class := range []string{"DISK_GB", "VCPU"} {
			caller.must(http.StatusCreated, http.MethodPost, "", "/resource_providers/"+provider+"/inventories",
				`{"resource_class":"`+class+`","total":4}`)
		}
	}

	for _, order := range [][]string{{placementRoot, second}, {second, placementRoot}} {
		held := `{"` + order[0] + `":{"resources":{"VCPU":1,"DISK_GB":1}},"` + order[1] + `":{"resources":{"DISK_GB":2}}}`
		caller.must(http.StatusNoContent, http.MethodPut, "1.12", "/allocations/"+placementOwner,
			`{"allocations":`+held+`,"project_id":"project","user_id":"user"}`)

		listed := string(caller.must(http.StatusOK, http.MethodGet, "1.12", "/allocations/"+placementOwner, ""))

		assert.Regexp(t, order[0]+`.*"VCPU":1,"DISK_GB":1.*`+order[1]+`.*"DISK_GB":2`, listed)
	}
}
