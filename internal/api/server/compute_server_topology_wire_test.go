package server_test

import (
	"net/http"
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
	adminStatus, _, adminBody := computeVersionCall(t, instance, admin, "latest", http.MethodGet,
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
