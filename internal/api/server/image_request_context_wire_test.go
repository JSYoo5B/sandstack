package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/middleware/context.py#L71-L84
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L1487-L1494
func TestImageTaskRecordsTheReceivedRequestIDWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	tooLong := strings.Repeat("x", 65)

	for _, sent := range []string{"trace", "req-trace", tooLong} {
		image := createPolicyImage(t, instance, token, `{"disk_format":"qcow2","container_format":"bare"}`)
		status, body := imagePolicySend(t, instance, http.MethodPut, imagesPath+"/"+image+"/stage", qcow2Text(""), token,
			map[string]string{"Content-Type": "application/octet-stream"})
		require.Equal(t, http.StatusNoContent, status, "%s", body)

		status, headers, body := request(t, instance, http.MethodPost, imagesPath+"/"+image+"/import",
			`{"method":{"name":"glance-direct"}}`, map[string]string{"X-Auth-Token": token, "X-Openstack-Request-Id": sent})
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		status, body = imagePolicySend(t, instance, http.MethodGet, imagesPath+"/"+image+"/tasks", "", token, nil)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed struct {
			Tasks []struct {
				RequestID string `json:"request_id"`
			} `json:"tasks"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.Len(t, listed.Tasks, 1)

		answered := headers.Get("X-Openstack-Request-Id")
		if sent == tooLong {
			assert.NotContains(t, answered, tooLong)
			assert.Equal(t, answered, listed.Tasks[0].RequestID)
			continue
		}
		assert.Equal(t, "req-trace", answered)
		assert.Equal(t, sent, listed.Tasks[0].RequestID)
	}
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/policy.py#L248-L261
func TestImageCreateOwnerRefusalWithoutAProjectWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, `{"scope":"system"}`).ID

	nullStatus, nullOwner := imagePolicySend(t, instance, http.MethodPost, imagesPath, `{"owner":null}`, token, nil)
	emptyStatus, emptyOwner := imagePolicySend(t, instance, http.MethodPost, imagesPath, `{"owner":""}`, token, nil)

	assert.Equal(t, http.StatusForbidden, nullStatus)
	assert.Contains(t, string(nullOwner), refusedImageRule("add_image"))
	assert.Equal(t, http.StatusForbidden, emptyStatus)
	assert.Contains(t, string(emptyOwner), "You are not permitted to create images owned by ''")
}
