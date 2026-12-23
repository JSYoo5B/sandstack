package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/image_data.py#L490-L505
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/image_members.py
func TestImageMembersAndDeactivationAcrossVisibilityWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	owner := imagePolicyToken(t, instance, tokenProjectID(t, authenticate(t, instance)), "member")
	projectID := createPolicyProject(t, instance, admin, "consumer")
	consumer := imagePolicyToken(t, instance, projectID, "member")
	path := imagesPath + "/" + createPolicyImage(t, instance, owner,
		`{"container_format":"bare","disk_format":"raw"}`)
	send := func(method, target, body, token, contentType string, want int) []byte {
		t.Helper()
		status, data := imagePolicySend(t, instance, method, target, body, token,
			map[string]string{"Content-Type": contentType})
		require.Equal(t, want, status, "%s %s: %s", method, target, data)
		return data
	}
	visibility := func(value string) {
		t.Helper()
		send(http.MethodPatch, path, `[{"op":"replace","path":"/visibility","value":"`+value+`"}]`, owner,
			imagePatchMedia, http.StatusOK)
	}
	send(http.MethodPut, path+"/file", "data", owner, "application/octet-stream", http.StatusNoContent)
	send(http.MethodPost, path+"/members", `{"member":"`+projectID+`"}`, owner, "application/json", http.StatusOK)
	send(http.MethodPut, path+"/members/"+projectID, `{"status":"accepted"}`, consumer, "application/json",
		http.StatusOK)

	visibility("private")
	send(http.MethodGet, path, "", consumer, "", http.StatusNotFound)
	send(http.MethodGet, path+"/members", "", owner, "", http.StatusForbidden)
	visibility("shared")
	var listed struct {
		Members []struct {
			Status string `json:"status"`
		} `json:"members"`
	}
	require.NoError(t, json.Unmarshal(send(http.MethodGet, path+"/members", "", owner, "", http.StatusOK), &listed))
	require.Len(t, listed.Members, 1)
	assert.Equal(t, "accepted", listed.Members[0].Status)

	send(http.MethodPost, path+"/actions/deactivate", "", admin, "", http.StatusNoContent)
	for _, token := range []string{owner, consumer} {
		data := send(http.MethodGet, path+"/file", "", token, "", http.StatusForbidden)
		assert.Contains(t, string(data), "The requested image has been deactivated. Image data download is forbidden.")
	}
	assert.Equal(t, "data", string(send(http.MethodGet, path+"/file", "", admin, "", http.StatusOK)))
	data := send(http.MethodPut, path+"/file", "other", owner, "application/octet-stream", http.StatusConflict)
	assert.Contains(t, string(data), "Image status transition from deactivated to saving is not allowed")

	send(http.MethodPost, path+"/actions/reactivate", "", admin, "", http.StatusNoContent)
	assert.Equal(t, "data", string(send(http.MethodGet, path+"/file", "", consumer, "", http.StatusOK)))
}
