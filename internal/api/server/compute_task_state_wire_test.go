package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pendingSnapshotServer struct {
	instance      *httptest.Server
	member, admin string
}

func newPendingSnapshotServer(t *testing.T) pendingSnapshotServer {
	t.Helper()
	instance := startServer(t, "")
	pending := pendingSnapshotServer{
		instance: instance,
		member:   memberProjectToken(t, instance),
		admin:    issueAdminToken(t, instance, "").ID,
	}
	server := "/servers/" + fixtureServerID
	status, _, body := computeCall(t, instance, pending.member, http.MethodPost,
		server+"/os-volume_attachments", `{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut, "/_sandstack/compute/hold-images", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = computeCall(t, instance, pending.member, http.MethodPost, server+"/action",
		`{"createImage":{"name":"held"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	return pending
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L141-L185
func TestNovaPendingTaskRefusesServerActionsWire(t *testing.T) {
	pending := newPendingSnapshotServer(t)
	server := "/servers/" + fixtureServerID
	busy := func(method string) string {
		return "Cannot '" + method + "' instance " + fixtureServerID +
			" while it is in task_state image_snapshot_pending"
	}
	inactive := func(method string) string {
		return "Cannot '" + method + "' instance " + fixtureServerID + " while it is in vm_state active"
	}

	for _, check := range []struct {
		method, path, body, message string
	}{
		{http.MethodPost, "/action", `{"os-stop":null}`, busy("stop")},
		{http.MethodPost, "/action", `{"os-start":null}`, inactive("start")},
		{http.MethodPost, "/action", `{"reboot":{"type":"SOFT"}}`, busy("reboot")},
		{http.MethodPost, "/action", `{"reboot":{"type":"HARD"}}`, busy("reboot")},
		{http.MethodPost, "/action", `{"pause":null}`, busy("pause")},
		{http.MethodPost, "/action", `{"unpause":null}`, inactive("unpause")},
		{http.MethodPost, "/action", `{"suspend":null}`, busy("suspend")},
		{http.MethodPost, "/action", `{"resume":null}`, inactive("resume")},
		{http.MethodPost, "/action", `{"rescue":null}`, busy("rescue")},
		{http.MethodPost, "/action", `{"unrescue":null}`, inactive("unrescue")},
		{http.MethodPost, "/action", `{"rebuild":{"imageRef":"` + fixtureImageID + `"}}`, busy("rebuild")},
		{http.MethodPost, "/action", `{"resize":{"flavorRef":"2"}}`, busy("resize")},
		{http.MethodPost, "/action", `{"confirmResize":null}`, inactive("confirmResize")},
		{http.MethodPost, "/action", `{"revertResize":null}`, inactive("revertResize")},
		{http.MethodPost, "/action", `{"shelve":null}`, busy("shelve")},
		{http.MethodPost, "/action", `{"shelveOffload":null}`, inactive("shelveOffload")},
		{http.MethodPost, "/action", `{"unshelve":null}`, inactive("unshelve")},
		{http.MethodPost, "/action", `{"restore":null}`, inactive("restore")},
		{http.MethodPost, "/action", `{"changePassword":{"adminPass":"example"}}`, busy("changePassword")},
		{http.MethodPost, "/action", `{"createImage":{"name":"again"}}`, busy("createImage")},
		{http.MethodPost, "/action",
			`{"createBackup":{"name":"b","backup_type":"daily","rotation":1}}`, busy("createBackup")},
		{http.MethodPost, "/action", `{"migrate":null}`, busy("migrate")},
		{http.MethodPost, "/action",
			`{"os-migrateLive":{"host":null,"block_migration":false,"disk_over_commit":false}}`,
			busy("os-migrateLive")},
		{http.MethodPost, "/action", `{"trigger_crash_dump":null}`, busy("trigger_crash_dump")},
		{http.MethodPost, "/os-interface", `{"interfaceAttachment":{}}`, busy("attach_interface")},
		{http.MethodDelete, "/os-interface/00000000-0000-0000-0000-000000000000", "", busy("detach_interface")},
		{http.MethodDelete, "/os-volume_attachments/" + fixtureVolumeID, "", busy("detach_volume")},
	} {
		t.Run(check.body+check.path, func(t *testing.T) {
			version := "2.1"
			if check.body == `{"trigger_crash_dump":null}` {
				version = "2.17"
			}

			status, headers, body := computeVersionCall(t, pending.instance, pending.admin, version,
				check.method, server+check.path, check.body)

			requireNovaMessage(t, http.StatusConflict, "conflictingRequest", check.message, status, headers, body)
		})
	}
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L5958-L5966
func TestNovaActionsAcceptingAPendingTaskWire(t *testing.T) {
	server := "/servers/" + fixtureServerID
	for _, check := range []struct {
		name, method, path, body string
		status                   int
	}{
		{"lock", http.MethodPost, "/action", `{"lock":null}`, http.StatusAccepted},
		{"unlock", http.MethodPost, "/action", `{"unlock":null}`, http.StatusAccepted},
		{"reset state", http.MethodPost, "/action", `{"os-resetState":{"state":"active"}}`, http.StatusAccepted},
		{"force delete", http.MethodPost, "/action", `{"forceDelete":null}`, http.StatusAccepted},
		{"delete", http.MethodDelete, "", "", http.StatusNoContent},
		{"metadata", http.MethodPost, "/metadata", `{"metadata":{"role":"web"}}`, http.StatusOK},
	} {
		t.Run(check.name, func(t *testing.T) {
			pending := newPendingSnapshotServer(t)

			status, _, body := computeCall(t, pending.instance, pending.admin,
				check.method, server+check.path, check.body)

			assert.Equal(t, check.status, status, "%s", body)
		})
	}

	t.Run("evacuate", func(t *testing.T) {
		pending := newPendingSnapshotServer(t)
		status, _, body := computeVersionCall(t, pending.instance, pending.admin, "2.11", http.MethodPut,
			"/os-services/force-down", `{"host":"sandstack","binary":"nova-compute","forced_down":true}`)
		require.Equal(t, http.StatusOK, status, "%s", body)

		status, _, body = computeVersionCall(t, pending.instance, pending.admin, "2.14", http.MethodPost,
			server+"/action", `{"evacuate":{}}`)

		require.Equal(t, http.StatusOK, status, "%s", body)
		status, _, body = computeCall(t, pending.instance, pending.admin, http.MethodGet, server, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Contains(t, string(body), `"status":"ERROR"`)
		assert.Contains(t, string(body), `"OS-EXT-STS:task_state":null`)
	})
}
