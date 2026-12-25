package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const glanceTimestampPattern = `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$`

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1751-L1869
func TestGlanceImageLinksTimestampsAndVirtualSizeWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	payload, err := os.ReadFile(filepath.Join("fixtures", "blank.qcow2"))
	require.NoError(t, err)

	status, headers, body := request(t, instance, http.MethodPost, imagesPath,
		`{"name":"glance links","container_format":"bare","disk_format":"qcow2"}`,
		map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"})
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created map[string]any
	require.NoError(t, json.Unmarshal(body, &created))
	id := created["id"].(string)

	assert.Equal(t, instance.URL+"/v2/images/"+id, headers.Get("Location"))
	assert.Equal(t, "/v2/images/"+id, created["self"])
	assert.Equal(t, "/v2/images/"+id+"/file", created["file"])
	assert.Equal(t, "/v2/schemas/image", created["schema"])
	assert.Regexp(t, glanceTimestampPattern, created["created_at"])
	assert.Regexp(t, glanceTimestampPattern, created["updated_at"])
	assert.Nil(t, created["virtual_size"])

	status, headers, body = request(t, instance, http.MethodPut, imagesPath+"/"+id+"/file", string(payload),
		map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/octet-stream"})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Equal(t, "text/html; charset=UTF-8", headers.Get("Content-Type"))

	status, _, body = request(t, instance, http.MethodGet, imagesPath+"/"+id, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var uploaded map[string]any
	require.NoError(t, json.Unmarshal(body, &uploaded))
	assert.EqualValues(t, 1048576, uploaded["virtual_size"])
	assert.EqualValues(t, len(payload), uploaded["size"])

	query := url.Values{"name": {"glance links"}}
	status, _, body = request(t, instance, http.MethodGet, imagesPath+"?"+query.Encode(), "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct {
		Images []map[string]any `json:"images"`
		First  string           `json:"first"`
		Schema string           `json:"schema"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	assert.Equal(t, "/v2/images?name=glance+links", listed.First)
	assert.Equal(t, "/v2/schemas/images", listed.Schema)
	require.Len(t, listed.Images, 1)
	assert.Equal(t, "/v2/images/"+id, listed.Images[0]["self"])

	status, _, body = request(t, instance, http.MethodGet, imagesPath+"/"+fixtureImageID, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var fixture map[string]any
	require.NoError(t, json.Unmarshal(body, &fixture))
	assert.EqualValues(t, 1048576, fixture["virtual_size"])
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1855-L1871
func TestGlanceImageListLinksKeepLastValueInRequestOrderWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}

	status, _, body := request(t, instance, http.MethodGet,
		imagesPath+"?name=fixture-image&limit=1&status=queued&status=active", "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var page struct {
		First string `json:"first"`
		Next  string `json:"next"`
	}
	require.NoError(t, json.Unmarshal(body, &page))

	assert.Equal(t, "/v2/images?name=fixture-image&limit=1&status=active", page.First)
	assert.Equal(t, "/v2/images?name=fixture-image&limit=1&status=active&marker="+fixtureImageID, page.Next)

	status, _, body = request(t, instance, http.MethodGet, imagesPath+"?sort_key=unknown", "",
		map[string]string{"X-Auth-Token": provider.Token(), "Accept": "application/json"})

	assert.Equal(t, http.StatusBadRequest, status)
	assert.JSONEq(t, `{"message": "Invalid sort key: unknown. It must be one of the following: name, status, `+
		`container_format, disk_format, size, id, created_at, updated_at.<br /><br />\n\n\n", `+
		`"code": "400 Bad Request", "title": "Bad Request"}`, string(body))
}

// https://github.com/Pylons/webob/blob/1.8.11/src/webob/exc.py#L232-L377
func TestGlanceImageErrorsFollowAcceptWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	missing := "00000000-0000-4000-8000-000000000000"
	path := imagesPath + "/" + missing

	for _, test := range []struct {
		name        string
		accept      string
		contentType string
		body        string
	}{
		{"json", "application/json", "application/json",
			`{"message": "No image found with ID ` + missing + `<br /><br />\n\n\n", ` +
				`"code": "404 Not Found", "title": "Not Found"}`},
		{"any", "*/*", "text/html; charset=UTF-8",
			"<html>\n <head>\n  <title>404 Not Found</title>\n </head>\n <body>\n  <h1>404 Not Found</h1>\n" +
				"  No image found with ID " + missing + "<br /><br />\n\n\n\n </body>\n</html>"},
		{"absent", "", "text/plain; charset=UTF-8",
			"404 Not Found\n\nNo image found with ID " + missing + "\n\n   "},
		{"plain", "text/plain", "text/plain; charset=UTF-8",
			"404 Not Found\n\nNo image found with ID " + missing + "\n\n   "},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := map[string]string{"X-Auth-Token": provider.Token()}
			if test.accept != "" {
				headers["Accept"] = test.accept
			}

			status, responseHeaders, body := request(t, instance, http.MethodGet, path, "", headers)

			assert.Equal(t, http.StatusNotFound, status)
			assert.Equal(t, test.contentType, responseHeaders.Get("Content-Type"))
			assert.Equal(t, test.body, string(body))
		})
	}
}

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L1835-L1857
func TestGlanceImageNoContentTypesWire(t *testing.T) {
	instance := startServer(t, "")
	ownFixtureImage(t, instance)
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, _, body := request(t, instance, http.MethodPost, imagesPath, `{"name":"no content","visibility":"shared"}`,
		map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"})
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	image := imagesPath + "/" + created.ID

	for _, step := range []struct {
		method, path, contentType string
	}{
		{http.MethodPut, image + "/tags/kept", "text/html; charset=UTF-8"},
		{http.MethodDelete, image + "/tags/kept", "text/html; charset=UTF-8"},
		{http.MethodGet, image + "/file", ""},
		{http.MethodPost, fixtureImagePath() + "/actions/deactivate", "text/html; charset=UTF-8"},
		{http.MethodPost, fixtureImagePath() + "/actions/reactivate", "text/html; charset=UTF-8"},
		{http.MethodDelete, image, "text/html; charset=UTF-8"},
	} {
		status, headers, body := request(t, instance, step.method, step.path, "", auth)

		assert.Equal(t, http.StatusNoContent, status, "%s %s: %s", step.method, step.path, body)
		assert.Equal(t, step.contentType, headers.Get("Content-Type"), "%s %s", step.method, step.path)
	}
}

func fixtureImagePath() string {
	return imagesPath + "/" + fixtureImageID
}
