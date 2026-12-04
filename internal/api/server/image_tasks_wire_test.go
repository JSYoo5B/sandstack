package server_test

import (
	"encoding/json"
	"net/http"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const tasksPath = imagePath + "/v2/tasks"

func TestImageTasksGoneWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	taskPath := tasksPath + "/00000000-0000-4000-8000-000000000000"
	gone := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, imagePath + "/v2/schemas/task", ""},
		{http.MethodGet, imagePath + "/v2/schemas/tasks", ""},
		{http.MethodGet, tasksPath + "?limit=1&sort_key=status&sort_dir=asc&status=success", ""},
		{http.MethodPost, tasksPath, `{"type":"import","input":{}}`},
		{http.MethodPost, tasksPath, `not json`},
		{http.MethodGet, taskPath, ""},
		{http.MethodDelete, taskPath, ""},
	}

	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/tasks.py#L22-L42
	for _, route := range gone {
		status, headers, body := request(t, instance, route.method, route.path, route.body, auth)

		assert.Equal(t, http.StatusGone, status, "%s %s", route.method, route.path)
		assert.Equal(t, tasksGoneMessage, glanceErrorMessage(t, body), "%s %s", route.method, route.path)
		assert.Regexp(t, `^req-[0-9a-f-]{36}$`, headers.Get("X-Openstack-Request-Id"))
	}

	for _, route := range gone {
		status, _, body := request(t, instance, route.method, route.path, route.body, nil)

		assert.Equal(t, http.StatusUnauthorized, status, "%s %s %s", route.method, route.path, body)
	}

	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/wsgi.py#L503-L509
	for _, route := range gone {
		if route.method == http.MethodPost {
			continue
		}
		status, _, body := request(t, instance, route.method, route.path, `{}`, auth)

		assert.Equal(t, http.StatusBadRequest, status, "%s %s", route.method, route.path)
		assert.Equal(t, "A body is not expected with this request.", glanceErrorMessage(t, body))
	}

	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/router.py#L564-L591
	allowed := map[string][]string{
		imagePath + "/v2/schemas/task": {"GET"},
		tasksPath:                      {"GET", "POST"},
		taskPath:                       {"GET", "DELETE"},
	}
	for path, methods := range allowed {
		status, headers, _ := request(t, instance, http.MethodPut, path, "", auth)

		assert.Equal(t, http.StatusMethodNotAllowed, status, path)
		assert.ElementsMatch(t, methods, headers.Values("Allow"), path)
	}
}

func TestImageTaskInfoWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	otherAuth := map[string]string{"X-Auth-Token": authenticateSecond(t, instance).Token()}
	create := func(visibility string) string {
		t.Helper()
		status, _, data := request(t, instance, http.MethodPost, imagesPath,
			`{"name":"tasks","visibility":"`+visibility+`","disk_format":"qcow2","container_format":"bare"}`, auth)
		require.Equal(t, http.StatusCreated, status, "%s", data)
		var image struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(data, &image))
		return image.ID
	}
	importImage := func(id, body string) string {
		t.Helper()
		status, _, data := request(t, instance, http.MethodPut, imagesPath+"/"+id+"/stage", qcow2Text(""),
			map[string]string{"X-Auth-Token": auth["X-Auth-Token"], "Content-Type": "application/octet-stream"})
		require.Equal(t, http.StatusNoContent, status, "%s", data)
		status, headers, data := request(t, instance, http.MethodPost, imagesPath+"/"+id+"/import", body, auth)
		require.Equal(t, http.StatusAccepted, status, "%s", data)
		return headers.Get("X-Openstack-Request-Id")
	}
	readTasks := func(id string, headers map[string]string) []map[string]any {
		t.Helper()
		status, responseHeaders, data := request(t, instance, http.MethodGet, imagesPath+"/"+id+"/tasks", "", headers)
		require.Equal(t, http.StatusOK, status, "%s", data)
		requireJSON(t, responseHeaders)
		var body struct {
			Tasks []map[string]any `json:"tasks"`
		}
		require.NoError(t, json.Unmarshal(data, &body))
		require.NotNil(t, body.Tasks, "%s", data)
		return body.Tasks
	}
	community := create("community")
	private := create("private")
	assert.Empty(t, readTasks(fixtureImageID, auth))
	assert.Empty(t, readTasks(community, auth))

	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L599-L614
	requestID := importImage(community,
		`{"method":{"name":"glance-direct","uri":"literal%20uri"},"all_stores":false,"stores":["ignored"]}`)
	found := readTasks(community, auth)

	require.Len(t, found, 1)
	task := found[0]
	assert.Regexp(t, `^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, task["id"])
	assert.Equal(t, "api_image_import", task["type"])
	assert.Equal(t, "success", task["status"])
	assert.NotEmpty(t, task["owner"])
	assert.NotEmpty(t, task["user_id"])
	assert.Equal(t, community, task["image_id"])
	assert.Equal(t, requestID, task["request_id"])
	assert.Equal(t, map[string]any{
		"image_id": community,
		"import_req": map[string]any{
			"method":     map[string]any{"name": "glance-direct", "uri": "literal%20uri"},
			"all_stores": false,
			"stores":     []any{"ignored"},
		},
		"backend": []any{nil},
	}, task["input"])
	assert.Equal(t, map[string]any{"image_id": community}, task["result"])
	assert.Contains(t, task, "message")
	assert.Nil(t, task["message"])
	assert.Contains(t, task, "deleted_at")
	assert.Nil(t, task["deleted_at"])
	assert.Equal(t, false, task["deleted"])
	timestamp := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.000000$`)
	for _, field := range []string{"created_at", "updated_at", "expires_at"} {
		assert.Regexp(t, timestamp, task[field], field)
	}
	assert.Equal(t, task["created_at"], task["updated_at"])
	assert.Len(t, task, 15)

	assert.Empty(t, readTasks(community, otherAuth))

	for _, id := range []string{private, "00000000-0000-4000-8000-000000000000"} {
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"/"+id+"/tasks", "", otherAuth)

		assert.Equal(t, http.StatusNotFound, status, id)
		assert.Equal(t, "The resource could not be found.", glanceErrorMessage(t, body))
	}

	status, _, body := request(t, instance, http.MethodGet, imagesPath+"/"+community+"/tasks", `{}`, auth)

	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, "A body is not expected with this request.", glanceErrorMessage(t, body))

	status, _, _ = request(t, instance, http.MethodGet, imagesPath+"/"+community+"/tasks", "", nil)

	assert.Equal(t, http.StatusUnauthorized, status)

	status, _, _ = request(t, instance, http.MethodDelete, imagesPath+"/"+community, "", auth)
	require.Equal(t, http.StatusNoContent, status)
	status, _, _ = request(t, instance, http.MethodGet, imagesPath+"/"+community+"/tasks", "", auth)

	assert.Equal(t, http.StatusNotFound, status)
}
