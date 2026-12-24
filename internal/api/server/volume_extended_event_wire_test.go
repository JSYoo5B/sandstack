package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

type extendedVolumeWire struct {
	instance *httptest.Server
	token    string
	action   string
}

func newExtendedVolumeWire(t *testing.T, instance *httptest.Server) extendedVolumeWire {
	t.Helper()
	provider := authenticate(t, instance)
	return extendedVolumeWire{
		instance: instance, token: provider.Token(),
		action: volumePath + "/" + volumeProjectID(t, provider) + "/volumes/" + fixtureVolumeID + "/action",
	}
}

func (w extendedVolumeWire) attach(t *testing.T) {
	t.Helper()
	status, _, body := request(t, w.instance, http.MethodPost,
		computePath+"/servers/"+fixtureServerID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`"}}`, map[string]string{"X-Auth-Token": w.token})
	require.Equal(t, http.StatusOK, status, "%s", body)
}

func (w extendedVolumeWire) extend(t *testing.T) {
	t.Helper()
	status, _, body := request(t, w.instance, http.MethodPost, w.action, `{"os-extend":{"new_size":3}}`,
		map[string]string{"X-Auth-Token": w.token, "OpenStack-API-Version": "volume 3.42"})
	require.Equal(t, http.StatusAccepted, status, "%s", body)
}

func (w extendedVolumeWire) finish(t *testing.T, action string) {
	t.Helper()
	status, _, body := request(t, w.instance, http.MethodPut, volumeExtensionControl(fixtureVolumeID, action), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
}

func (w extendedVolumeWire) read(t *testing.T, path string, target any) {
	t.Helper()
	status, _, body := request(t, w.instance, http.MethodGet,
		computePath+"/servers/"+fixtureServerID+"/os-instance-actions"+path, "",
		map[string]string{"X-Auth-Token": w.token, "OpenStack-API-Version": "compute 2.51"})
	require.Equal(t, http.StatusOK, status, "%s", body)
	require.NoError(t, json.Unmarshal(body, target))
}

type extendAction struct {
	Action    string  `json:"action"`
	RequestID string  `json:"request_id"`
	ProjectID string  `json:"project_id"`
	UserID    string  `json:"user_id"`
	Message   *string `json:"message"`
	Events    []struct {
		Event  string `json:"event"`
		Result string `json:"result"`
	} `json:"events"`
}

func (w extendedVolumeWire) extendActions(t *testing.T) []extendAction {
	t.Helper()
	var listed struct {
		Actions []extendAction `json:"instanceActions"`
	}
	w.read(t, "", &listed)
	var extended []extendAction
	for _, action := range listed.Actions {
		if action.Action == "extend_volume" {
			extended = append(extended, action)
		}
	}
	return extended
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/manager.py#L3003-L3024
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/compute/nova.py#L216-L227
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L6208-L6216
func TestFinishedExtensionRecordsServerActionWire(t *testing.T) {
	t.Run("completed by control", func(t *testing.T) {
		w := newExtendedVolumeWire(t, startServer(t, ""))
		w.attach(t)
		w.extend(t)
		require.Empty(t, w.extendActions(t))

		w.finish(t, "complete-extend")

		recorded := w.extendActions(t)
		require.Len(t, recorded, 1)
		assert.Equal(t, appidentity.AdminProjectID, recorded[0].ProjectID)
		assert.Equal(t, appidentity.AdminUserID, recorded[0].UserID)
		assert.Nil(t, recorded[0].Message)
		assert.Regexp(t, `^req-[0-9a-f-]{36}$`, recorded[0].RequestID)
		var shown struct {
			Action extendAction `json:"instanceAction"`
		}
		w.read(t, "/"+recorded[0].RequestID, &shown)
		require.Len(t, shown.Action.Events, 1)
		assert.Equal(t, "compute_extend_volume", shown.Action.Events[0].Event)
		assert.Equal(t, "Success", shown.Action.Events[0].Result)
	})
	t.Run("completed with the request", func(t *testing.T) {
		w := newExtendedVolumeWire(t, startCompletingServer(t))
		w.attach(t)

		w.extend(t)

		assert.Len(t, w.extendActions(t), 1)
	})
	t.Run("failed", func(t *testing.T) {
		w := newExtendedVolumeWire(t, startServer(t, ""))
		w.attach(t)
		w.extend(t)

		w.finish(t, "fail-extend")

		assert.Empty(t, w.extendActions(t))
	})
	t.Run("not attached", func(t *testing.T) {
		w := newExtendedVolumeWire(t, startServer(t, ""))
		w.extend(t)

		w.finish(t, "complete-extend")

		assert.Empty(t, w.extendActions(t))
	})
}
