package server_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newLockedServer(t *testing.T) (instance *httptest.Server, member, admin string) {
	t.Helper()
	instance = startServer(t, "")
	member = memberProjectToken(t, instance)
	admin = issueAdminToken(t, instance, "").ID
	server := "/servers/" + fixtureServerID
	status, _, body := computeCall(t, instance, member, http.MethodPost,
		server+"/os-volume_attachments", `{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = computeCall(t, instance, member, http.MethodPost, server+"/metadata",
		`{"metadata":{"role":"web"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = computeCall(t, instance, member, http.MethodPost, server+"/action", `{"lock":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	return instance, member, admin
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L246-L252
func TestNovaLockRefusesMembersBeforeStateChecksWire(t *testing.T) {
	instance, member, _ := newLockedServer(t)
	server := "/servers/" + fixtureServerID
	locked := "Instance " + fixtureServerID + " is locked"
	invalid := func(action string) string {
		return "Instance " + fixtureServerID + " is in an invalid state for '" + action + "'"
	}

	for _, check := range []struct {
		method, path, body string
		message            string
	}{
		{http.MethodPost, "/action", `{"os-stop":null}`, locked},
		{http.MethodPost, "/action", `{"os-start":null}`, locked},
		{http.MethodPost, "/action", `{"reboot":{"type":"SOFT"}}`, locked},
		{http.MethodPost, "/action", `{"reboot":{"type":"HARD"}}`, locked},
		{http.MethodPost, "/action", `{"pause":null}`, locked},
		{http.MethodPost, "/action", `{"unpause":null}`, locked},
		{http.MethodPost, "/action", `{"suspend":null}`, locked},
		{http.MethodPost, "/action", `{"resume":null}`, locked},
		{http.MethodPost, "/action", `{"rescue":null}`, locked},
		{http.MethodPost, "/action", `{"unrescue":null}`, locked},
		{http.MethodPost, "/action", `{"rebuild":{"imageRef":"` + fixtureImageID + `"}}`, locked},
		{http.MethodPost, "/action", `{"resize":{"flavorRef":"2"}}`, locked},
		{http.MethodPost, "/action", `{"confirmResize":null}`, locked},
		{http.MethodPost, "/action", `{"revertResize":null}`, locked},
		{http.MethodPost, "/action", `{"shelve":null}`, locked},
		{http.MethodPost, "/action", `{"unshelve":null}`, locked},
		{http.MethodPost, "/action", `{"changePassword":{"adminPass":"example"}}`, invalid("changePassword")},
		{http.MethodPost, "/action", `{"forceDelete":null}`, locked},
		{http.MethodPost, "/action", `{"restore":null}`, invalid("restore")},
		{http.MethodPost, "/os-volume_attachments", `{"volumeAttachment":{"volumeId":"` + fixtureVolumeID + `"}}`,
			locked},
		{http.MethodPost, "/os-interface", `{"interfaceAttachment":{}}`, locked},
		{http.MethodDelete, "/os-interface/00000000-0000-0000-0000-000000000000", "", locked},
		{http.MethodDelete, "/os-volume_attachments/" + fixtureVolumeID, "", locked},
		{http.MethodPost, "/metadata", `{"metadata":{"role":"web"}}`, locked},
		{http.MethodDelete, "/metadata/role", "", locked},
		{http.MethodDelete, "", "", locked},
	} {
		t.Run(check.method+check.path+check.body, func(t *testing.T) {
			status, headers, body := computeCall(t, instance, member, check.method, server+check.path, check.body)

			requireNovaMessage(t, http.StatusConflict, "conflictingRequest", check.message, status, headers, body)
		})
	}

	for _, body := range []string{`{"reboot":{}}`, `{"resize":{}}`, `{"rebuild":{}}`} {
		status, headers, response := computeCall(t, instance, member, http.MethodPost, server+"/action", body)

		requireNovaFault(t, http.StatusBadRequest, "badRequest", status, headers, response)
	}

	status, _, body := computeCall(t, instance, member, http.MethodPost, server+"/action",
		`{"createImage":{"name":"locked"}}`)
	assert.Equal(t, http.StatusAccepted, status, "%s", body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L4734-L4736
func TestNovaLockOnAdminOnlyActionsWire(t *testing.T) {
	instance, _, admin := newLockedServer(t)
	server := "/servers/" + fixtureServerID

	for _, check := range []struct {
		body    string
		status  int
		message string
	}{
		{`{"shelveOffload":null}`, http.StatusConflict,
			"Cannot 'shelveOffload' instance " + fixtureServerID + " while it is in vm_state active"},
		{`{"restore":null}`, http.StatusConflict,
			"Cannot 'restore' instance " + fixtureServerID + " while it is in vm_state active"},
		{`{"os-stop":null}`, http.StatusAccepted, ""},
		{`{"os-start":null}`, http.StatusAccepted, ""},
		{`{"forceDelete":null}`, http.StatusAccepted, ""},
	} {
		status, headers, body := computeCall(t, instance, admin, http.MethodPost, server+"/action", check.body)

		require.Equal(t, check.status, status, "%s: %s", check.body, body)
		if check.message != "" {
			requireNovaMessage(t, check.status, "conflictingRequest", check.message, status, headers, body)
		}
	}
}
