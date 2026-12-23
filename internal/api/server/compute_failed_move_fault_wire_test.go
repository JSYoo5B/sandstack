package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/quotas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/scheduler/utils.py#L957-L997
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L80-L154
func TestNovaFailedMoveFaultWire(t *testing.T) {
	for _, test := range []struct {
		name, body, message string
		code                int
		details             string
	}{
		{
			name: "cold migration", body: `{"migrate":null}`, code: http.StatusInternalServerError,
			message: "No valid host was found. ",
			details: "Traceback (most recent call last):\nnova.exception.NoValidHost: No valid host was found. \n",
		},
		{
			name: "forced live migration", code: http.StatusBadRequest,
			body:    `{"os-migrateLive":{"host":"sandstack","block_migration":false,"disk_over_commit":false}}`,
			message: "Unable to migrate instance (" + fixtureServerID + ") to current host (sandstack).",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			instance := startServer(t, "")
			_, projectID := primaryComputeToken(t, instance)
			admin := computeRoleToken(t, instance, projectID, "admin")
			path := "/servers/" + fixtureServerID
			computeVersionCall(t, instance, admin, "2.1", http.MethodPost, path+"/action", test.body)
			status, _, body := computeVersionCall(t, instance, admin, "2.1", http.MethodGet, path, "")
			require.Equal(t, http.StatusOK, status, "%s", body)
			assert.Contains(t, string(body), `"status":"ACTIVE"`)
			assert.NotContains(t, string(body), `"fault"`)

			computeVersionCall(t, instance, admin, "2.1", http.MethodPost, path+"/action",
				`{"os-resetState":{"state":"error"}}`)

			_, _, body = computeVersionCall(t, instance, admin, "2.1", http.MethodGet, path, "")
			var shown struct {
				Server struct {
					Fault map[string]any `json:"fault"`
				} `json:"server"`
			}
			require.NoError(t, json.Unmarshal(body, &shown))
			assert.EqualValues(t, test.code, shown.Server.Fault["code"])
			assert.Equal(t, test.message, shown.Server.Fault["message"])
			if test.details == "" {
				assert.NotContains(t, shown.Server.Fault, "details")
				return
			}
			assert.Equal(t, test.details, shown.Server.Fault["details"])
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/admin_actions.py#L77-L101
func TestNovaStateResetKeepsPowerStateWire(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	path := "/servers/" + fixtureServerID
	show := func() (string, int) {
		_, _, body := computeVersionCall(t, instance, admin, "2.1", http.MethodGet, path, "")
		var shown struct {
			Server struct {
				Status string `json:"status"`
				Power  int    `json:"OS-EXT-STS:power_state"`
			} `json:"server"`
		}
		require.NoError(t, json.Unmarshal(body, &shown))
		return shown.Server.Status, shown.Server.Power
	}

	for _, step := range []struct {
		action, status string
		power          int
	}{
		{action: `{"pause":null}`, status: "PAUSED", power: 3},
		{action: `{"os-resetState":{"state":"error"}}`, status: "ERROR", power: 3},
		{action: `{"os-stop":null}`, status: "SHUTOFF", power: 4},
		{action: `{"os-resetState":{"state":"active"}}`, status: "ACTIVE", power: 4},
		{action: `{"reboot":{"type":"HARD"}}`, status: "ACTIVE", power: 1},
	} {
		status, _, body := computeVersionCall(t, instance, admin, "2.1", http.MethodPost, path+"/action", step.action)
		require.Equal(t, http.StatusAccepted, status, "%s: %s", step.action, body)

		shownStatus, power := show()
		assert.Equal(t, step.status, shownStatus, step.action)
		assert.Equal(t, step.power, power, step.action)
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/conductor/manager.py#L1381-L1416
func TestNovaFailedEvacuationErrorStateWire(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	path := "/servers/" + fixtureServerID
	computeVersionCall(t, instance, admin, "2.1", http.MethodPost, path+"/action", `{"os-stop":null}`)
	status, _, body := computeVersionCall(t, instance, admin, "2.11", http.MethodPut, "/os-services/force-down",
		`{"host":"sandstack","binary":"nova-compute","forced_down":true}`)
	require.Equal(t, http.StatusOK, status, "%s", body)

	status, _, body = computeVersionCall(t, instance, admin, "2.95", http.MethodPost, path+"/action",
		`{"evacuate":{}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)

	_, _, body = computeVersionCall(t, instance, admin, "2.1", http.MethodGet, path, "")
	var shown struct {
		Server struct {
			Status    string         `json:"status"`
			VMState   string         `json:"OS-EXT-STS:vm_state"`
			Power     int            `json:"OS-EXT-STS:power_state"`
			TaskState *string        `json:"OS-EXT-STS:task_state"`
			Fault     map[string]any `json:"fault"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	assert.Equal(t, "ERROR", shown.Server.Status)
	assert.Equal(t, 4, shown.Server.Power)
	assert.Equal(t, "error", shown.Server.VMState)
	assert.Nil(t, shown.Server.TaskState)
	assert.EqualValues(t, http.StatusInternalServerError, shown.Server.Fault["code"])
	assert.Equal(t, "No valid host was found. ", shown.Server.Fault["message"])

	_, _, body = computeVersionCall(t, instance, admin, "2.59", http.MethodGet, "/os-migrations", "")
	assert.Contains(t, string(body), `"status":"error"`)

	_, _, body = computeVersionCall(t, instance, admin, "2.84", http.MethodGet, path+"/os-instance-actions", "")
	var actions struct {
		Actions []struct {
			Action    string  `json:"action"`
			Message   *string `json:"message"`
			RequestID string  `json:"request_id"`
		} `json:"instanceActions"`
	}
	require.NoError(t, json.Unmarshal(body, &actions))
	require.NotEmpty(t, actions.Actions)
	require.Equal(t, "evacuate", actions.Actions[0].Action)
	require.NotNil(t, actions.Actions[0].Message)
	assert.Equal(t, "Error", *actions.Actions[0].Message)

	_, _, body = computeVersionCall(t, instance, admin, "2.84", http.MethodGet,
		path+"/os-instance-actions/"+actions.Actions[0].RequestID, "")
	assert.Contains(t, string(body), `"event":"rebuild_server"`)
	assert.Contains(t, string(body), `"result":"Error"`)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/network/neutron.py#L549-L553
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/manager.py#L192-L217
func TestNovaInterfaceAttachOverPortQuotaFaultWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	serverID := bootImageServer(t, clients.compute, "web", fixtureImageID)
	_, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "")
	limit := 1
	_, err := quotas.Update(t.Context(), adminNetworkClient(t, instance.URL, admin.ID), projectID,
		quotas.UpdateOpts{Port: &limit}).Extract()
	require.NoError(t, err)
	member := clients.compute.ProviderClient.Token()
	status, _, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost,
		"/servers/"+serverID+"/os-interface", `{"interfaceAttachment":{"net_id":"`+fixtureNetworkID+`"}}`)
	assert.Equal(t, http.StatusForbidden, status)
	assert.JSONEq(t, `{"forbidden":{"code":403,"message":"Maximum number of ports exceeded"}}`, string(body))

	require.NoError(t, servers.ResetState(t.Context(),
		adminComputeClient(t, instance, ""), serverID, servers.StateError).ExtractErr())

	got, err := servers.Get(t.Context(), clients.compute, serverID).Extract()
	require.NoError(t, err)
	assert.Equal(t, http.StatusRequestEntityTooLarge, got.Fault.Code)
	assert.Equal(t, "Maximum number of ports exceeded", got.Fault.Message)
}
