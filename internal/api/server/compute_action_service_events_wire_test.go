package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/instanceactions"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type actionStep struct {
	event, result string
	details       any
}

type actionEventServer struct {
	instance  *httptest.Server
	clients   bootClients
	id, admin string
}

func newActionEventServer(t *testing.T) actionEventServer {
	t.Helper()
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	_, projectID := primaryComputeToken(t, instance)
	return actionEventServer{
		instance: instance, clients: clients,
		id:    bootImageServer(t, clients.compute, "web", fixtureImageID),
		admin: computeRoleToken(t, instance, projectID, "admin"),
	}
}

func (s actionEventServer) act(t *testing.T, body string) string {
	t.Helper()
	status, headers, response := computeCall(t, s.instance, s.admin, http.MethodPost, "/servers/"+s.id+"/action", body)
	require.Less(t, status, http.StatusMultipleChoices, "%s", response)
	return headers.Get("X-Openstack-Request-Id")
}

func (s actionEventServer) control(t *testing.T, path string) {
	t.Helper()
	status, _, body := request(t, s.instance, http.MethodPut, "/_sandstack/compute"+path, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
}

// steps returns the action's message and its events, newest first.
func (s actionEventServer) steps(t *testing.T, requestID string) (any, []actionStep) {
	t.Helper()
	return shownActionSteps(t, s.instance, s.admin, s.id, requestID)
}

func shownActionSteps(
	t *testing.T, instance *httptest.Server, admin, serverID, requestID string,
) (any, []actionStep) {
	t.Helper()
	action, events := actionEvents(t, instance, admin, "2.84", serverID, requestID)
	var steps []actionStep
	for _, event := range events {
		steps = append(steps, actionStep{event["event"].(string), event["result"].(string), event["details"]})
	}
	return action["message"], steps
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5169-L5215
func TestNovaLockEventsWire(t *testing.T) {
	server := newActionEventServer(t)
	locked := servers.Lock(t.Context(), server.clients.compute, server.id)
	require.NoError(t, locked.ExtractErr())
	unlocked := servers.Unlock(t.Context(), server.clients.compute, server.id)
	require.NoError(t, unlocked.ExtractErr())
	latest := *server.clients.compute
	latest.Microversion = "2.84"

	for event, requestID := range map[string]string{
		"api_lock":   locked.Header.Get("X-Openstack-Request-Id"),
		"api_unlock": unlocked.Header.Get("X-Openstack-Request-Id"),
	} {
		message, steps := server.steps(t, requestID)
		assert.Nil(t, message)
		assert.Equal(t, []actionStep{{event, "Success", nil}}, steps)

		detail, err := instanceactions.Get(t.Context(), &latest, server.id, requestID).Extract()
		require.NoError(t, err)
		require.NotNil(t, detail.Events)
		require.Len(t, *detail.Events, 1)
		assert.Equal(t, event, (*detail.Events)[0].Event)
		assert.Equal(t, "Success", (*detail.Events)[0].Result)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/admin_actions.py#L78-L95
func TestNovaResetStateHasNoEventsWire(t *testing.T) {
	server := newActionEventServer(t)

	message, steps := server.steps(t, server.act(t, `{"os-resetState":{"state":"active"}}`))

	assert.Nil(t, message)
	assert.Empty(t, steps)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5297-L5435
func TestNovaShelvedVolumeEventsWire(t *testing.T) {
	server := newActionEventServer(t)
	server.act(t, `{"shelve":null}`)
	volumeID := createBootableVolume(t, server.instance, server.clients.volume)
	compute := *server.clients.compute
	compute.Microversion = "2.20"

	attached := volumeattach.Create(t.Context(), &compute, server.id, volumeattach.CreateOpts{VolumeID: volumeID})
	require.NoError(t, attached.Err)
	detached := volumeattach.Delete(t.Context(), &compute, server.id, volumeID)
	require.NoError(t, detached.ExtractErr())

	_, steps := server.steps(t, attached.Header.Get("X-Openstack-Request-Id"))
	assert.Equal(t, []actionStep{{"api_attach_volume", "Success", nil}}, steps)
	_, steps = server.steps(t, detached.Header.Get("X-Openstack-Request-Id"))
	assert.Equal(t, []actionStep{{"api_detach_volume", "Success", nil}}, steps)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3732-L3768
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/volume/cinder.py#L335-L346
func TestNovaVolumeBackedImageEventsWire(t *testing.T) {
	server := bootVolumeBackedServer(t)
	admin := issueAdminToken(t, server.instance, "")
	createImage := func(expected int) string {
		status, headers, body := computeCall(t, server.instance, server.token, http.MethodPost,
			"/servers/"+server.id+"/action", `{"createImage":{"name":"db-snap"}}`)
		require.Equal(t, expected, status, "%s", body)
		return headers.Get("X-Openstack-Request-Id")
	}
	accepted := createImage(http.StatusAccepted)
	status, _, body := request(t, server.instance, http.MethodPut,
		"/volume/v3/"+admin.Project.ID+"/os-quota-sets/"+server.volume(t, server.rootID).TenantID,
		`{"quota_set":{"gigabytes":0}}`, map[string]string{"X-Auth-Token": admin.ID})
	require.Equal(t, http.StatusOK, status, "%s", body)
	refused := createImage(http.StatusForbidden)

	message, steps := shownActionSteps(t, server.instance, admin.ID, server.id, accepted)
	assert.Nil(t, message)
	assert.Equal(t, []actionStep{{"api_snapshot_instance", "Success", nil}}, steps)

	message, steps = shownActionSteps(t, server.instance, admin.ID, server.id, refused)
	assert.Equal(t, "Error", message)
	assert.Equal(t, []actionStep{
		{"api_snapshot_instance", "Error", "Quota exceeded for resources: snapshots"},
	}, steps)
	status, _, body = computeCall(t, server.instance, admin.ID, http.MethodPost,
		"/servers/"+server.id+"/action", `{"os-resetState":{"state":"error"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	_, fault := actionEventServer{instance: server.instance, id: server.id}.shown(t, admin.ID)
	assert.Nil(t, fault)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4085-L4095
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L5786-L5797
func TestNovaStoppedServerEventsWire(t *testing.T) {
	server := newActionEventServer(t)
	rebuild := `{"rebuild":{"imageRef":"` + fixtureImageID + `"}}`
	rebuilt := []actionStep{
		{"compute_rebuild_instance", "Success", nil},
		{"rebuild_server", "Success", nil},
	}
	_, steps := server.steps(t, server.act(t, rebuild))
	assert.Equal(t, rebuilt, steps)
	server.act(t, `{"os-stop":null}`)

	_, steps = server.steps(t, server.act(t, rebuild))

	stopped := actionStep{"compute_stop_instance", "Success", nil}
	assert.Equal(t, append([]actionStep{stopped}, rebuilt...), steps)

	server.act(t, `{"resize":{"flavorRef":"2"}}`)
	_, steps = server.steps(t, server.act(t, `{"revertResize":null}`))

	assert.Equal(t, []actionStep{
		stopped,
		{"compute_finish_revert_resize", "Success", nil},
		{"compute_revert_resize", "Success", nil},
	}, steps)

	server.control(t, "/hold-actions")
	held := server.act(t, rebuild)
	server.control(t, "/servers/"+server.id+"/fail-action")
	message, steps := server.steps(t, held)

	assert.Equal(t, "Error", message)
	assert.Equal(t, []actionStep{
		{"compute_rebuild_instance", "Error", "Injected action failure"},
		{"rebuild_server", "Success", nil},
	}, steps)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L357-L364
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L418-L435
func TestNovaFailedColdMigrationEventsWire(t *testing.T) {
	server := newActionEventServer(t)
	expect := func(requestID, operation string) {
		t.Helper()
		message, steps := server.steps(t, requestID)
		details := "No valid host was found. No valid host found for " + operation
		assert.Equal(t, "Error", message)
		assert.Equal(t, []actionStep{
			{"cold_migrate", "Error", details},
			{"conductor_migrate_server", "Error", details},
		}, steps)
	}

	expect(server.act(t, `{"migrate":null}`), "cold migrate")

	server.control(t, "/hold-actions")
	resize := server.act(t, `{"resize":{"flavorRef":"2"}}`)
	server.control(t, "/servers/"+server.id+"/fail-action")
	expect(resize, "resize")
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1068-L1090
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/exception.py#L1822-L1823
func TestNovaUnshelveWithoutImageEventsWire(t *testing.T) {
	server := newActionEventServer(t)
	server.act(t, `{"shelve":null}`)
	imageClient := newSnapshotImageClient(t, server.clients.compute.ProviderClient)
	shelved := imagesNamed(t, imageClient, "web-shelved")
	require.Len(t, shelved, 1)
	require.NoError(t, images.Delete(t.Context(), imageClient, shelved[0].ID).ExtractErr())

	message, steps := server.steps(t, server.act(t, `{"unshelve":null}`))

	assert.Equal(t, "Error", message)
	assert.Equal(t, []actionStep{{"get_image_info", "Error", fmt.Sprintf(
		"Error during unshelve instance %s: Unshelve attempted but the image %s cannot be found.",
		server.id, shelved[0].ID)}}, steps)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L8725-L8752
func TestNovaDetachOfUnattachedPortEventsWire(t *testing.T) {
	server := newActionEventServer(t)
	const portID = "50000000-0000-4000-8000-000000000009"
	status, headers, body := computeCall(t, server.instance, server.admin, http.MethodDelete,
		"/servers/"+server.id+"/os-interface/"+portID, "")
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	message, steps := server.steps(t, headers.Get("X-Openstack-Request-Id"))

	assert.Equal(t, "Error", message)
	assert.Equal(t, []actionStep{
		{"compute_detach_interface", "Error", "Port " + portID + " is not attached"},
	}, steps)
	server.act(t, `{"os-resetState":{"state":"error"}}`)
	shown, err := servers.Get(t.Context(), server.clients.compute, server.id).Extract()
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, shown.Fault.Code)
	assert.Equal(t, "Port "+portID+" is not attached", shown.Fault.Message)
}

const (
	heldBackup   = `{"createBackup":{"name":"nightly","backup_type":"daily","rotation":2}}`
	heldSnapshot = `{"createImage":{"name":"snap"}}`
)

func (s actionEventServer) shown(t *testing.T, token string) (string, map[string]any) {
	t.Helper()
	status, _, body := computeCall(t, s.instance, token, http.MethodGet, "/servers/"+s.id, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		Server struct {
			Status string         `json:"status"`
			Fault  map[string]any `json:"fault"`
		} `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	return shown.Server.Status, shown.Server.Fault
}

func (s actionEventServer) assertFault(t *testing.T, exception, message string) {
	t.Helper()
	status, fault := s.shown(t, s.admin)
	assert.Equal(t, "ERROR", status)
	assert.EqualValues(t, http.StatusInternalServerError, fault["code"])
	assert.Equal(t, message, fault["message"])
	assert.Contains(t, fault["details"], "nova.exception."+exception+": "+message)
	_, fault = s.shown(t, s.clients.compute.ProviderClient.Token())
	assert.Equal(t, message, fault["message"])
	assert.NotContains(t, fault, "details")
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4570-L4693
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2360-L2389
func TestNovaHeldImageOutcomeWire(t *testing.T) {
	for _, test := range []struct {
		name, action, outcome, fault string
		message                      any
		finished                     actionStep
	}{
		{
			name: "completed backup", action: heldBackup, outcome: "complete-image",
			finished: actionStep{"compute_backup_instance", "Success", nil},
		},
		{
			name: "failed backup", action: heldBackup, outcome: "fail-image", message: "Error",
			fault:    "Injected action failure",
			finished: actionStep{"compute_backup_instance", "Error", "Injected action failure"},
		},
		{
			name: "completed snapshot", action: heldSnapshot, outcome: "complete-image",
			finished: actionStep{"compute_snapshot_instance", "Success", nil},
		},
		{
			name: "failed snapshot", action: heldSnapshot, outcome: "fail-image",
			fault:    "Injected action failure",
			finished: actionStep{"compute_snapshot_instance", "Success", nil},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := newActionEventServer(t)
			server.control(t, "/hold-images")
			requestID := server.act(t, test.action)
			message, steps := server.steps(t, requestID)
			assert.Nil(t, message)
			assert.Empty(t, steps)

			server.control(t, "/servers/"+server.id+"/"+test.outcome)

			message, steps = server.steps(t, requestID)
			assert.Equal(t, test.message, message)
			assert.Equal(t, []actionStep{test.finished}, steps)
			status, fault := server.shown(t, server.admin)
			assert.Equal(t, "ACTIVE", status)
			assert.Nil(t, fault)
			server.act(t, `{"os-resetState":{"state":"error"}}`)
			if test.fault == "" {
				_, fault = server.shown(t, server.admin)
				assert.Nil(t, fault)
				return
			}
			server.assertFault(t, "NovaException", test.fault)
			shown, err := servers.Get(t.Context(), server.clients.compute, server.id).Extract()
			require.NoError(t, err)
			assert.Equal(t, http.StatusInternalServerError, shown.Fault.Code)
			assert.Equal(t, test.fault, shown.Fault.Message)
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4600-L4693
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L2367-L2402
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/exception.py#L1543-L1558
func TestNovaInterruptedImageEventsWire(t *testing.T) {
	for _, test := range []struct{ name, action, event, taskState string }{
		{"backup", heldBackup, "compute_backup_instance", "image_backup"},
		{"snapshot", heldSnapshot, "compute_snapshot_instance", "image_snapshot_pending"},
	} {
		t.Run(test.name+" by delete", func(t *testing.T) {
			server := newActionEventServer(t)
			server.control(t, "/hold-images")
			requestID := server.act(t, test.action)

			require.NoError(t, servers.Delete(t.Context(), server.clients.compute, server.id).ExtractErr())

			message, steps := server.steps(t, requestID)
			assert.Nil(t, message)
			assert.Equal(t, []actionStep{{test.event, "Success", nil}}, steps)
		})
		for _, state := range []string{"error", "active"} {
			t.Run(test.name+" by reset to "+state, func(t *testing.T) {
				server := newActionEventServer(t)
				server.control(t, "/hold-images")
				requestID := server.act(t, test.action)

				server.act(t, `{"os-resetState":{"state":"`+state+`"}}`)

				conflict := "Conflict updating instance " + server.id + ". Expected: {'task_state': ['" +
					test.taskState + "']}. Actual: {'task_state': None}"
				message, steps := server.steps(t, requestID)
				assert.Equal(t, "Error", message)
				assert.Equal(t, []actionStep{{test.event, "Error", conflict}}, steps)
				if state == "active" {
					_, fault := server.shown(t, server.admin)
					assert.Nil(t, fault)
					server.act(t, `{"os-resetState":{"state":"error"}}`)
				}
				server.assertFault(t, "UnexpectedTaskStateError", conflict)
			})
		}
		t.Run(test.name+" while the compute service is down", func(t *testing.T) {
			server := newActionEventServer(t)
			server.control(t, "/hold-images")
			requestID := server.act(t, test.action)
			status, _, body := computeVersionCall(t, server.instance, server.admin, "2.11", http.MethodPut,
				"/os-services/force-down", `{"host":"sandstack","binary":"nova-compute","forced_down":true}`)
			require.Equal(t, http.StatusOK, status, "%s", body)

			require.NoError(t, servers.Delete(t.Context(), server.clients.compute, server.id).ExtractErr())

			message, steps := server.steps(t, requestID)
			assert.Nil(t, message)
			assert.Empty(t, steps)
		})
	}
}
