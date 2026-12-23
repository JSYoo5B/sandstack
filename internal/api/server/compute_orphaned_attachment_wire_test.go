package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L56-L126
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volume_attachments.py#L390-L420
func TestComputeKeepsAttachmentsAdministratorsRemoveWire(t *testing.T) {
	const detach = `{"os-reset_status":{"status":"available","attach_status":"detached"}}`
	detachRefusal := `{"badRequest":{"code":400,"message":"Invalid volume: Invalid input received: ` +
		`Invalid volume: Unable to detach volume. Volume status must be 'in-use' and ` +
		`attach_status must be 'attached' to detach. (HTTP 400)"}}`
	missing := `{"itemNotFound":{"code":404,"message":"Volume ` + fixtureVolumeID + ` could not be found."}}`
	for _, test := range []struct {
		name, action, refusal string
		status                int
	}{
		{name: "reset status", status: http.StatusBadRequest, refusal: detachRefusal},
		{name: "force delete", action: `{"os-force_delete":{}}`, status: http.StatusNotFound, refusal: missing},
		{name: "unmanage", action: `{"os-unmanage":{}}`, status: http.StatusNotFound, refusal: missing},
	} {
		t.Run(test.name, func(t *testing.T) {
			instance := startServer(t, "")
			member, projectID := primaryComputeToken(t, instance)
			admin := computeRoleToken(t, instance, projectID, "admin")
			server := "/servers/" + fixtureServerID
			collection := server + "/os-volume_attachments"
			attach := `{"volumeAttachment":{"volumeId":"` + fixtureVolumeID + `"}}`
			call := func(method, path, body string) (int, []byte) {
				t.Helper()
				status, _, response := computeVersionCall(t, instance, member, "2.1", method, path, body)
				return status, response
			}
			administer := func(body string) {
				t.Helper()
				status, _, response := request(t, instance, http.MethodPost,
					volumePath+"/"+projectID+"/volumes/"+fixtureVolumeID+"/action", body,
					map[string]string{"X-Auth-Token": admin})
				require.Equal(t, http.StatusAccepted, status, "%s", response)
			}
			status, response := call(http.MethodPost, collection, attach)
			require.Equal(t, http.StatusOK, status, "%s", response)

			administer(detach)
			if test.action != "" {
				administer(test.action)
			}
			_, shown := call(http.MethodGet, server, "")
			_, listed := call(http.MethodGet, collection, "")
			detachStatus, detached := call(http.MethodDelete, collection+"/"+fixtureVolumeID, "")
			deleteStatus, deleted := call(http.MethodDelete, server, "")

			assert.Contains(t, string(shown), `"os-extended-volumes:volumes_attached":[{"id":"`+fixtureVolumeID+`"}]`)
			assert.Contains(t, string(listed), `"volumeId":"`+fixtureVolumeID+`"`)
			assert.Equal(t, test.status, detachStatus, "%s", detached)
			assert.JSONEq(t, test.refusal, string(detached))
			assert.Equal(t, http.StatusNoContent, deleteStatus, "%s", deleted)
		})
	}
}
