package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/server_metadata.py#L81-L92
func TestNovaServerMetadataItemMismatchWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	reader := computeRoleToken(t, instance, projectID, "reader")
	unknown := "00000000-0000-4000-8000-000000000000"
	put := func(token, serverID string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, instance, token, "2.1", http.MethodPut,
			"/servers/"+serverID+"/metadata/a", `{"meta":{"b":"1"}}`)
	}

	status, headers, body := put(member, fixtureServerID)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Request body and URI mismatch", status, headers, body)

	status, headers, body = put(member, unknown)
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
		"Instance "+unknown+" could not be found.", status, headers, body)

	status, _, body = put(reader, fixtureServerID)
	require.Equal(t, http.StatusForbidden, status, "%s", body)
}
