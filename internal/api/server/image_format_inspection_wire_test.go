package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/location.py#L597-L697
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L289-L296
func TestGlanceUploadRejectsDataThatFailsFormatInspectionWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	create := func() string {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPost, imagesPath,
			`{"name":"format inspection","container_format":"bare","disk_format":"qcow2"}`,
			map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"})
		require.Equal(t, http.StatusCreated, status, "%s", body)
		var created struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(body, &created))
		return created.ID
	}
	upload := func(id, data, accept string) (int, http.Header, string) {
		t.Helper()
		status, headers, body := request(t, instance, http.MethodPut, imagesPath+"/"+id+"/file", data,
			map[string]string{
				"X-Auth-Token": provider.Token(), "Content-Type": "application/octet-stream", "Accept": accept,
			})
		return status, headers, string(body)
	}
	backingFile := qcow2Bytes()
	backingFile[15] = 1

	for _, test := range []struct {
		name, data, accept, contentType, body string
	}{
		{
			"raw data as json", "hello", "application/json", "application/json",
			`{"message": "The request media type application/octet-stream is not supported by this server.` +
				`\n<br /><br />\nImage disk_format qcow2 does not match stream data raw", ` +
				`"code": "415 Unsupported Media Type", "title": "Unsupported Media Type"}`,
		},
		{
			"raw data as html", "hello", "text/html", "text/html; charset=UTF-8",
			"<html>\n <head>\n  <title>415 Unsupported Media Type</title>\n </head>\n <body>\n" +
				"  <h1>415 Unsupported Media Type</h1>\n" +
				"  The request media type application/octet-stream is not supported by this server.\n" +
				"<br /><br />\nImage disk_format qcow2 does not match stream data raw\n </body>\n</html>",
		},
		{
			"raw data as text", "hello", "", "text/plain; charset=UTF-8",
			"415 Unsupported Media Type\n\nThe request media type application/octet-stream is not supported " +
				"by this server. \n\n Image disk_format qcow2 does not match stream data raw",
		},
		{
			"unsafe qcow2", string(backingFile), "", "text/plain; charset=UTF-8",
			"415 Unsupported Media Type\n\nThe request media type application/octet-stream is not supported " +
				"by this server. \n\n Image failed safety checks",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := create()

			status, headers, body := upload(id, test.data, test.accept)

			assert.Equal(t, http.StatusUnsupportedMediaType, status)
			assert.Equal(t, test.contentType, headers.Get("Content-Type"))
			assert.Equal(t, test.body, body)
			status, _, detail := request(t, instance, http.MethodGet, imagesPath+"/"+id, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", detail)
			var image map[string]any
			require.NoError(t, json.Unmarshal(detail, &image))
			assert.Equal(t, "queued", image["status"])
			assert.Nil(t, image["size"])
			assert.Nil(t, image["virtual_size"])
			assert.NotEmpty(t, image["checksum"])
			assert.Equal(t, "sha512", image["os_hash_algo"])
		})
	}
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L582-L598
func TestGlanceUploadRejectsWrongMediaTypeWithWebObBodyWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	status, _, body := request(t, instance, http.MethodPost, imagesPath,
		`{"name":"media type","container_format":"bare","disk_format":"qcow2"}`,
		map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"})
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &created))

	status, _, body = request(t, instance, http.MethodPut, imagesPath+"/"+created.ID+"/file", "hello",
		map[string]string{
			"X-Auth-Token": provider.Token(), "Content-Type": "Text/Plain; charset=utf-8", "Accept": "application/json",
		})

	assert.Equal(t, http.StatusUnsupportedMediaType, status)
	assert.JSONEq(t, `{"message": "The request media type Text/Plain; charset=utf-8 is not supported by this server.`+
		`\n<br /><br />\nInvalid content type Text/Plain", "code": "415 Unsupported Media Type", `+
		`"title": "Unsupported Media Type"}`, string(body))
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/location.py#L653-L665
func TestGlanceDirectImportOfMismatchedDataFailsTaskWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, _, body := request(t, instance, http.MethodPost, imagesPath,
		`{"name":"failed import","container_format":"bare","disk_format":"qcow2"}`,
		map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"})
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	path := imagesPath + "/" + created.ID
	status, _, body = request(t, instance, http.MethodPut, path+"/stage", "hello",
		map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/octet-stream"})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	status, _, body = request(t, instance, http.MethodPost, path+"/import", `{"method":{"name":"glance-direct"}}`,
		map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"})

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, path, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var image map[string]any
	require.NoError(t, json.Unmarshal(body, &image))
	assert.Equal(t, "importing", image["status"])
	assert.EqualValues(t, 5, image["size"])
	assert.Nil(t, image["checksum"])
	assert.Nil(t, image["os_hash_value"])
	assert.Equal(t, "", image["os_glance_importing_to_stores"])
	assert.Equal(t, "", image["os_glance_failed_import"])
	status, _, body = request(t, instance, http.MethodGet, path+"/tasks", "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var tasks struct {
		Tasks []map[string]any `json:"tasks"`
	}
	require.NoError(t, json.Unmarshal(body, &tasks))
	require.Len(t, tasks.Tasks, 1)
	assert.Equal(t, "failure", tasks.Tasks[0]["status"])
	assert.Equal(t, "Task failed due to Internal Error", tasks.Tasks[0]["message"])
	assert.Contains(t, tasks.Tasks[0], "result")
	assert.Nil(t, tasks.Tasks[0]["result"])
}
