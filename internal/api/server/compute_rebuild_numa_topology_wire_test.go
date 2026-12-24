package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f flavorConstraintFixture) image(t *testing.T, name string, properties specs) string {
	t.Helper()
	fields := specs{"name": name, "container_format": "bare", "disk_format": "raw"}
	for key, value := range properties {
		fields[key] = value
	}
	encoded, err := json.Marshal(fields)
	require.NoError(t, err)
	return uploadPropertyImage(t, f.instance, f.token, string(encoded))
}

func (f flavorConstraintFixture) bootImage(t *testing.T, flavorID, imageID string) string {
	t.Helper()
	status, _, body := computeVersionCall(t, f.instance, f.token, "2.1", http.MethodPost, "/servers",
		`{"server":{"name":"web","flavorRef":"`+flavorID+`","imageRef":"`+imageID+`"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	return createdServerID(t, body)
}

func (f flavorConstraintFixture) act(t *testing.T, serverID, body string) (int, http.Header, []byte) {
	t.Helper()
	return computeVersionCall(t, f.instance, f.token, "2.1", http.MethodPost, "/servers/"+serverID+"/action", body)
}

func (f flavorConstraintFixture) deleteServer(t *testing.T, serverID string) {
	t.Helper()
	status, _, body := computeVersionCall(t, f.instance, f.token, "2.1", http.MethodDelete, "/servers/"+serverID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4051-L4091
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L2535-L2600
func TestNovaRebuildKeepsNUMATopologyWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	realtime := specs{"hw:cpu_policy": "mixed", "hw:cpu_realtime": "yes", "hw:cpu_realtime_mask": "^0"}
	assigned := func(first, second string) specs {
		return specs{
			"hw_numa_nodes": "2", "hw_numa_cpus.0": first, "hw_numa_cpus.1": second,
			"hw_numa_mem.0": "256", "hw_numa_mem.1": "256",
		}
	}
	for i, test := range []struct {
		name                  string
		flavor, before, after specs
		refused               bool
	}{
		{"nodes added", nil, nil, specs{"hw_numa_nodes": "2"}, true},
		{"nodes removed", nil, specs{"hw_numa_nodes": "2"}, nil, true},
		{"node count changed", nil, specs{"hw_numa_nodes": "2"}, specs{"hw_numa_nodes": "4"}, true},
		{"same nodes assigned", nil, specs{"hw_numa_nodes": "2"}, assigned("0-1", "2,3"), false},
		{"CPUs moved", nil, specs{"hw_numa_nodes": "2"}, assigned("0-2", "3"), true},
		{"same page size", specs{"hw:mem_page_size": "any"}, specs{"hw_mem_page_size": "2MB"},
			specs{"hw_mem_page_size": "2048"}, false},
		{"page size changed", specs{"hw:mem_page_size": "any"}, specs{"hw_mem_page_size": "2MB"},
			specs{"hw_mem_page_size": "1GB"}, true},
		{"policy named on a NUMA guest", specs{"hw:numa_nodes": "1"}, nil, specs{"hw_cpu_policy": "shared"}, true},
		{"policy named without NUMA", nil, nil, specs{"hw_cpu_policy": "shared"}, false},
		{"dedicated CPUs changed", realtime, nil, specs{"hw_cpu_realtime_mask": "^0-1"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			flavorID := fmt.Sprintf("numa-%d", i)
			fixture.flavor(t, flavorID, test.flavor)
			serverID := fixture.bootImage(t, flavorID, fixture.image(t, "before", test.before))
			defer fixture.deleteServer(t, serverID)
			after := fixture.image(t, "after", test.after)

			status, headers, body := fixture.act(t, serverID, `{"rebuild":{"imageRef":"`+after+`"}}`)

			if !test.refused {
				assert.Equal(t, http.StatusAccepted, status, "%s", body)
				return
			}
			requireNovaMessage(t, http.StatusBadRequest, "badRequest",
				"An instance's NUMA topology cannot be changed as part of a rebuild. "+
					"The image provided is invalid for this instance.", status, headers, body)
		})
	}
}
