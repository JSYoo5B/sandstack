package server_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const imageControls = "/_sandstack/image"

type heldImageImport struct {
	id   string
	call func(method, path, body string) (int, []byte)
	send func(action string) (int, []byte)
}

func (h heldImageImport) image(t *testing.T) map[string]any {
	t.Helper()
	status, data := h.call(http.MethodGet, imagesPath+"/"+h.id, "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	var image map[string]any
	require.NoError(t, json.Unmarshal(data, &image))
	return image
}

func (h heldImageImport) task(t *testing.T) map[string]any {
	t.Helper()
	status, data := h.call(http.MethodGet, imagesPath+"/"+h.id+"/tasks", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	var body struct {
		Tasks []map[string]any `json:"tasks"`
	}
	require.NoError(t, json.Unmarshal(data, &body))
	require.Len(t, body.Tasks, 1)
	return body.Tasks[0]
}

// The held states follow the lock and status that Glance saves before its flow runs.
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L640-L675
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/async_/flows/api_image_import.py#L1049-L1056
func TestHeldImageImportWire(t *testing.T) {
	const importBody = `{"method":{"name":"glance-direct"}}`
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	call := func(method, path, body string) (int, []byte) {
		status, _, data := request(t, instance, method, path, body, map[string]string{"X-Auth-Token": token})
		return status, data
	}
	control := func(method, path string) int {
		status, _, _ := request(t, instance, method, imageControls+path, "",
			map[string]string{"X-SandStack-Admin-Token": adminToken})
		return status
	}
	start := func(diskFormat, data string) heldImageImport {
		t.Helper()
		status, body := call(http.MethodPost, imagesPath,
			`{"disk_format":"`+diskFormat+`","container_format":"bare"}`)
		require.Equal(t, http.StatusCreated, status, "%s", body)
		var created struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		send := func(action string) (int, []byte) {
			status, _, body := request(t, instance, http.MethodPut, imagesPath+"/"+created.ID+action, data,
				map[string]string{"X-Auth-Token": token, "Content-Type": "application/octet-stream"})
			return status, body
		}
		status, body = send("/stage")
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		status, body = call(http.MethodPost, imagesPath+"/"+created.ID+"/import", importBody)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		return heldImageImport{id: created.ID, call: call, send: send}
	}
	require.Equal(t, http.StatusNoContent, control(http.MethodPut, "/hold-imports"))

	t.Run("complete", func(t *testing.T) {
		held := start("raw", "payload")
		path := imagesPath + "/" + held.id
		image, task := held.image(t), held.task(t)

		assert.Equal(t, "importing", image["status"])
		assert.EqualValues(t, 7, image["size"])
		assert.Nil(t, image["checksum"])
		assert.Equal(t, task["id"], image["os_glance_import_task"])
		assert.Equal(t, "", image["os_glance_importing_to_stores"])
		assert.Equal(t, "", image["os_glance_failed_import"])
		assert.Equal(t, "processing", task["status"])
		assert.Equal(t, "", task["message"])
		assert.Contains(t, task, "expires_at")
		assert.Nil(t, task["expires_at"])
		assert.Contains(t, task, "result")
		assert.Nil(t, task["result"])

		status, body := call(http.MethodGet, path+"/file", "")
		assert.Equal(t, http.StatusNoContent, status, "%s", body)
		status, body = call(http.MethodPost, path+"/import", importBody)
		assert.Equal(t, http.StatusConflict, status)
		assert.Equal(t, "Image needs to be staged before 'glance-direct' method can be used",
			glanceErrorMessage(t, body))
		for action, target := range map[string]string{"/stage": "uploading", "/file": "saving"} {
			status, body = held.send(action)
			assert.Equal(t, http.StatusConflict, status)
			assert.Equal(t, "Image status transition from importing to "+target+" is not allowed",
				glanceErrorMessage(t, body))
		}

		waitForImageSecond(t)
		require.Equal(t, http.StatusNoContent, control(http.MethodPut, "/images/"+held.id+"/complete-import"))
		finished, ended := held.image(t), held.task(t)

		assert.Equal(t, "active", finished["status"])
		assert.NotEmpty(t, finished["checksum"])
		assert.NotContains(t, finished, "os_glance_import_task")
		assert.NotEqual(t, image["updated_at"], finished["updated_at"])
		assert.Equal(t, "success", ended["status"])
		assert.Equal(t, map[string]any{"image_id": held.id}, ended["result"])
		assert.Equal(t, task["created_at"], ended["created_at"])
		assert.NotEqual(t, task["updated_at"], ended["updated_at"])
		updated, err := time.Parse(taskTimeLayout, ended["updated_at"].(string))
		require.NoError(t, err)
		assert.Equal(t, updated.Add(48*time.Hour).Format(taskTimeLayout), ended["expires_at"])
		status, body = call(http.MethodGet, path+"/file", "")
		assert.Equal(t, http.StatusOK, status)
		assert.Equal(t, "payload", string(body))
		assert.Equal(t, http.StatusConflict, control(http.MethodPut, "/images/"+held.id+"/fail-import"))
	})

	for name, tc := range map[string]struct{ diskFormat, action string }{
		"store failure":   {"raw", "/fail-import"},
		"refused content": {"qcow2", "/complete-import"},
	} {
		t.Run(name, func(t *testing.T) {
			held := start(tc.diskFormat, "payload")

			require.Equal(t, http.StatusNoContent, control(http.MethodPut, "/images/"+held.id+tc.action))
			image, task := held.image(t), held.task(t)

			assert.Equal(t, "importing", image["status"])
			assert.EqualValues(t, 7, image["size"])
			assert.Nil(t, image["checksum"])
			assert.NotContains(t, image, "os_glance_import_task")
			assert.Equal(t, "failure", task["status"])
			assert.Equal(t, "Task failed due to Internal Error", task["message"])
			assert.Nil(t, task["result"])
			assert.NotNil(t, task["expires_at"])
			assert.Equal(t, http.StatusConflict, control(http.MethodPut, "/images/"+held.id+"/complete-import"))
		})
	}

	t.Run("delete", func(t *testing.T) {
		held := start("raw", "payload")

		status, body := call(http.MethodDelete, imagesPath+"/"+held.id, "")

		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Equal(t, http.StatusNotFound, control(http.MethodPut, "/images/"+held.id+"/complete-import"))
	})

	require.Equal(t, http.StatusNoContent, control(http.MethodDelete, "/hold-imports"))
	assert.Equal(t, "active", start("raw", "payload").image(t)["status"])
	assert.Equal(t, http.StatusConflict, control(http.MethodPut, "/images/"+fixtureImageID+"/complete-import"))
	status, _, _ := request(t, instance, http.MethodPut, imageControls+"/hold-imports", "", nil)
	assert.Equal(t, http.StatusUnauthorized, status)
}

func TestResetStopsHoldingImageImports(t *testing.T) {
	instance := startServer(t, "")
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	for _, step := range []struct{ method, path string }{
		{http.MethodPut, imageControls + "/hold-imports"}, {http.MethodPost, "/_sandstack/reset"},
	} {
		status, _, body := request(t, instance, step.method, step.path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	call := func(method, path, body string) (int, []byte) {
		status, _, data := request(t, instance, method, path, body, auth)
		return status, data
	}
	image := createRawImage(t, call)
	status, _, body := request(t, instance, http.MethodPut, imagesPath+"/"+image.ID+"/stage", "payload",
		map[string]string{"X-Auth-Token": auth["X-Auth-Token"], "Content-Type": "application/octet-stream"})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	status, body = call(http.MethodPost, imagesPath+"/"+image.ID+"/import", `{"method":{"name":"glance-direct"}}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Equal(t, "active", readImageState(t, call, image.ID).Status)
}
