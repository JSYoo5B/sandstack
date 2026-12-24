package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_topology.py#L29-L82
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/server_topology.py#L21-L46
func TestComputeServerTopologyWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	reader := computeRoleToken(t, instance, projectID, "reader")
	admin := computeRoleToken(t, instance, projectID, "admin")
	topology := "/servers/" + fixtureServerID + "/topology"

	memberStatus, _, memberBody := computeVersionCall(t, instance, member, "2.78", http.MethodGet, topology, "")
	readerStatus, _, readerBody := computeVersionCall(t, instance, reader, "2.78", http.MethodGet, topology, "")
	adminStatus, _, adminBody := computeVersionCall(t, instance, admin, "2.101", http.MethodGet,
		topology+"?any=1", "")
	olderStatus, olderHeaders, older := computeVersionCall(t, instance, member, "2.77", http.MethodGet, topology, "")
	missingStatus, missingHeaders, missing := computeVersionCall(t, instance, member, "2.78", http.MethodGet,
		"/servers/missing/topology", "")

	require.Equal(t, http.StatusOK, memberStatus, "%s", memberBody)
	assert.JSONEq(t, `{"nodes":[],"pagesize_kb":null}`, string(memberBody))
	require.Equal(t, http.StatusOK, readerStatus, "%s", readerBody)
	assert.JSONEq(t, `{"nodes":[],"pagesize_kb":null}`, string(readerBody))
	require.Equal(t, http.StatusOK, adminStatus, "%s", adminBody)
	assert.JSONEq(t, `{"nodes":[],"pagesize_kb":null}`, string(adminBody))
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "The resource could not be found.",
		olderStatus, olderHeaders, older)
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "Instance missing could not be found.",
		missingStatus, missingHeaders, missing)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/server_topology.py#L46-L82
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L1168-L1237
func TestComputeServerTopologyNodesWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	for name, test := range map[string]struct {
		specs         map[string]string
		member, admin string
	}{
		"even nodes": {
			map[string]string{"hw:numa_nodes": "2"},
			`{"pagesize_kb":null,"nodes":[{"vcpu_set":[0,1],"siblings":[],"memory_mb":256},` +
				`{"vcpu_set":[2,3],"siblings":[],"memory_mb":256}]}`,
			`{"pagesize_kb":null,"nodes":[` +
				`{"vcpu_set":[0,1],"siblings":[],"memory_mb":256,"host_node":0,"cpu_pinning":{}},` +
				`{"vcpu_set":[2,3],"siblings":[],"memory_mb":256,"host_node":1,"cpu_pinning":{}}]}`,
		},
		"mixed CPUs on large pages": {
			map[string]string{"hw:cpu_policy": "mixed", "hw:cpu_dedicated_mask": "1,3", "hw:mem_page_size": "large"},
			`{"pagesize_kb":2048,"nodes":[{"vcpu_set":[0,1,2,3],"siblings":[],"memory_mb":512}]}`,
			`{"pagesize_kb":2048,"nodes":[{"vcpu_set":[0,1,2,3],"siblings":[],"memory_mb":512,` +
				`"host_node":0,"cpu_pinning":{"1":1,"3":3}}]}`,
		},
		"small pages": {
			map[string]string{"hw:mem_page_size": "small"},
			`{"pagesize_kb":4,"nodes":[{"vcpu_set":[0,1,2,3],"siblings":[],"memory_mb":512}]}`,
			`{"pagesize_kb":4,"nodes":[{"vcpu_set":[0,1,2,3],"siblings":[],"memory_mb":512,` +
				`"host_node":0,"cpu_pinning":{}}]}`,
		},
		"stated page size": {
			map[string]string{"hw:mem_page_size": "1GB"},
			`{"pagesize_kb":1048576,"nodes":[{"vcpu_set":[0,1,2,3],"siblings":[],"memory_mb":512}]}`,
			`{"pagesize_kb":1048576,"nodes":[{"vcpu_set":[0,1,2,3],"siblings":[],"memory_mb":512,` +
				`"host_node":0,"cpu_pinning":{}}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			flavorID := strings.ReplaceAll(name, " ", "-")
			fixture.flavor(t, flavorID, test.specs)
			status, _, body := computeVersionCall(t, fixture.instance, fixture.token, "2.78", http.MethodPost,
				"/servers", `{"server":{"name":"guest","flavorRef":"`+flavorID+`","imageRef":"`+fixtureImageID+
					`","networks":"none"}}`)
			require.Equal(t, http.StatusAccepted, status, "%s", body)
			path := "/servers/" + createdServerID(t, body) + "/topology"

			_, _, memberBody := computeVersionCall(t, fixture.instance, fixture.token, "2.78", http.MethodGet, path, "")
			_, _, adminBody := computeVersionCall(t, fixture.instance, fixture.admin, "2.78", http.MethodGet, path, "")

			assert.JSONEq(t, test.member, string(memberBody))
			assert.JSONEq(t, test.admin, string(adminBody))
		})
	}
}
