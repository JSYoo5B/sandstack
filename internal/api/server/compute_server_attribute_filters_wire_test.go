package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1497-L1526
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1587-L1603
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1826-L1838
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/db/main/api.py#L1963-L1993
func TestComputeServerAttributeFiltersWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member := clients.compute.ProviderClient.Token()
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	stoppedID := bootImageServer(t, clients.compute, "stopped", fixtureImageID)
	stopStatus, _, stopped := computeVersionCall(t, instance, member, "2.83", http.MethodPost,
		"/servers/"+stoppedID+"/action", `{"os-stop":null}`)
	require.Equal(t, http.StatusAccepted, stopStatus, "%s", stopped)
	waitForServer(t, clients.compute, stoppedID, "SHUTOFF")
	list := func(token, version, query string) []string {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, token, version, http.MethodGet, "/servers?"+query, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var ids []string
		for _, item := range decodeComputeList(t, body, "servers") {
			var id string
			require.NoError(t, json.Unmarshal(item["id"], &id))
			ids = append(ids, id)
		}
		return ids
	}
	both := []string{stoppedID, fixtureServerID}

	assert.ElementsMatch(t, []string{stoppedID}, list(member, "2.83", "vm_state=stopped"))
	assert.ElementsMatch(t, []string{stoppedID}, list(member, "2.83", "power_state=4"))
	assert.ElementsMatch(t, []string{fixtureServerID}, list(member, "2.83", "power_state=%5E1%24"))
	assert.ElementsMatch(t, both, list(member, "2.83", "availability_zone=%5Enov"))
	assert.ElementsMatch(t, both, list(member, "2.83", "created_at=%5E2[0-9]{3}-[0-9]{2}-[0-9]{2}%20"))
	assert.ElementsMatch(t, both, list(member, "2.83", "launched_at=."))
	assert.ElementsMatch(t, both, list(member, "2.83", "config_drive=%5E%24"))
	assert.Empty(t, list(member, "2.83", "config_drive=x"))
	assert.Empty(t, list(member, "2.83", "key_name=."))
	assert.Empty(t, list(member, "2.83", "terminated_at=."))
	assert.Empty(t, list(member, "2.83", "task_state=scheduling"))
	assert.Empty(t, list(member, "2.83", "user_id=someone-else"))
	assert.ElementsMatch(t, []string{fixtureServerID}, list(member, "2.83", "progress=0"))
	assert.ElementsMatch(t, []string{stoppedID}, list(member, "2.83", "status=SHUTOFF&vm_state=active"))
	assert.ElementsMatch(t, both, list(member, "2.82", "vm_state=stopped"))
	assert.ElementsMatch(t, []string{stoppedID}, list(admin, "2.82", "vm_state=stopped"))
	assert.ElementsMatch(t, []string{stoppedID}, list(admin, "2.1", "power_state=4"))

	status, headers, body := computeVersionCall(t, instance, member, "2.82", http.MethodGet,
		"/servers?key_name=(", "")
	requireNovaMessage(t, http.StatusBadRequest, "badRequest",
		"Invalid input for query parameters key_name. Value: (. '(' is not a 'regex'", status, headers, body)
}
