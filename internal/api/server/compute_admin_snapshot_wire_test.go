package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/utils.py#L1286-L1336
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/image/glance.py#L532-L543
func TestComputeAdminSnapshotsAnotherProjectsServerWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	serverID, projectID := bootSecondProjectServer(t, instance, "owned-elsewhere")
	admin := issueAdminToken(t, instance, "").ID
	auth := map[string]string{"X-Auth-Token": admin}
	act := func(body string) {
		t.Helper()
		status, _, response := computeCall(t, instance, admin, http.MethodPost, "/servers/"+serverID+"/action", body)
		require.Equal(t, http.StatusAccepted, status, "%s", response)
	}
	shared := func() {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet,
			"/image/v2/images?name=admin-snapshot", "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed struct {
			Images []struct {
				ID         string `json:"id"`
				Owner      string `json:"owner"`
				Status     string `json:"status"`
				Visibility string `json:"visibility"`
			} `json:"images"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.NotEmpty(t, listed.Images, "%s", body)
		for _, image := range listed.Images {
			assert.NotEqual(t, projectID, image.Owner)
			assert.Equal(t, "active", image.Status)
			status, _, members := request(t, instance, http.MethodGet,
				"/image/v2/images/"+image.ID+"/members", "", auth)
			require.Equal(t, http.StatusOK, status, "%s", members)
			assert.Contains(t, string(members), `"member_id":"`+projectID+`"`)
			assert.Contains(t, string(members), `"status":"pending"`)
		}
	}

	act(`{"createImage":{"name":"admin-snapshot"}}`)
	shared()
	act(`{"shelve":null}`)
	act(`{"unshelve":null}`)

	status, _, body := computeCall(t, instance, admin, http.MethodGet, "/servers/"+serverID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"status":"ACTIVE"`)
}
