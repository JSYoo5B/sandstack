package server_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageCacheRoutesWithoutCache(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	admin := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	member := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	cache := imagePath + "/v2/cache"
	const unsupported = "Caching via API is not supported at this site."
	const denied = "Access was denied to this resource."
	const broken = "The server has either erred or is incapable of performing the requested operation."

	for _, tc := range []struct {
		method, path, body string
		headers            map[string]string
		status             int
		message, allow     string
	}{
		{http.MethodGet, cache, "", admin, 404, unsupported, ""},
		{http.MethodGet, cache, "", member, 403, denied, ""},
		{http.MethodGet, cache, "{}", admin, 400, "A body is not expected with this request.", ""},
		{http.MethodDelete, cache, "", admin, 404, unsupported, ""},
		{http.MethodPut, cache + "/" + fixtureImageID, "", admin, 404, unsupported, ""},
		{http.MethodPut, cache + "/" + fixtureImageID, "", member, 403, denied, ""},
		{http.MethodDelete, cache + "/" + fixtureImageID, "", admin, 404, unsupported, ""},
		{http.MethodPut, cache + "/clean", "", admin, 404, "Image clean not found.", ""},
		{http.MethodDelete, cache + "/prune", "", admin, 500, broken, ""},
		{http.MethodGet, cache + "/nodes/x", "", admin, 404, unsupported, ""},
		{http.MethodPost, cache, "", admin, 405, "", "GET, DELETE"},
		{http.MethodPost, cache + "/clean", "", admin, 405, "", "DELETE, PUT"},
		{http.MethodPost, cache + "/nodes/x", "", admin, 405, "", "GET"},
	} {
		status, headers, body := request(t, instance, tc.method, tc.path, tc.body, tc.headers)

		require.Equal(t, tc.status, status, "%s %s: %s", tc.method, tc.path, body)
		assert.Equal(t, tc.allow, headers.Get("Allow"), tc.path)
		if tc.message != "" {
			assert.Equal(t, tc.message, glanceErrorMessage(t, body), "%s %s", tc.method, tc.path)
		}
	}
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/common/wsgi.py#L372-L404
func TestImageChunkedBodyByMethodWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	image := imagesPath + "/" + fixtureImageID

	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, image, 200},
		{http.MethodDelete, image + "/tags/absent", 404},
		{http.MethodPut, image + "/tags/chunked", 400},
		{http.MethodPost, image + "/actions/deactivate", 400},
	} {
		req, err := http.NewRequestWithContext(t.Context(), tc.method, instance.URL+tc.path,
			io.NopCloser(strings.NewReader("")))
		require.NoError(t, err)
		req.ContentLength = -1
		req.TransferEncoding = []string{"chunked"}
		req.Header.Set("X-Auth-Token", token)

		response, err := instance.Client().Do(req)

		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		assert.Equal(t, tc.status, response.StatusCode, "%s %s", tc.method, tc.path)
	}
}

func TestImageUndispatchedMethodsAndVersionPrefixes(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	image := imagesPath + "/" + fixtureImageID

	for _, tc := range []struct {
		method, path, allow string
		status              int
	}{
		{http.MethodTrace, imagesPath, "GET, POST", 405},
		{"PROPFIND", image, "GET, PATCH, DELETE", 405},
		{"PROPFIND", image + "/locations", "POST", 405},
		{"PROPFIND", image + "/tasks", "", 501},
		{http.MethodOptions, imagePath + "/v2/info/usage", "", 501},
		{http.MethodPost, image + "/tasks", "", 404},
		{"PROPFIND", imagePath + "/v2/nope", "", 501},
		{http.MethodOptions, imagePath + "/v2/nope", "", 501},
		{http.MethodOptions, imagePath + "/v2", "", 501},
		{http.MethodTrace, imagePath + "/v2/nope", "", 501},
		{http.MethodPatch, imagePath + "/v2/nope", "", 404},
	} {
		status, headers, body := request(t, instance, tc.method, tc.path, "", auth)

		require.Equal(t, tc.status, status, "%s %s: %s", tc.method, tc.path, body)
		assert.Equal(t, tc.allow, headers.Get("Allow"), tc.path)
		if tc.status == 405 {
			assert.Contains(t, string(body), "The method "+tc.method+" is not allowed for this resource.")
		}
		if tc.status == 501 {
			assert.Equal(t, "The server has either erred or is incapable of performing the requested operation.",
				glanceErrorMessage(t, body))
		}
		status, _, _ = request(t, instance, tc.method, tc.path, "", nil)
		assert.Equal(t, http.StatusUnauthorized, status, tc.path)
	}

	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodGet, imagePath + "/versions", 200},
		{http.MethodPost, imagePath + "/versions", 200},
		{http.MethodPost, imagePath, 300},
		{http.MethodGet, imagePath + "/v3/images", 300},
		{http.MethodGet, imagePath + "/v2.8/images", 300},
		{http.MethodGet, imagePath + "/nope", 300},
	} {
		status, _, body := request(t, instance, tc.method, tc.path, "", nil)

		require.Equal(t, tc.status, status, "%s %s: %s", tc.method, tc.path, body)
		assert.Contains(t, string(body), `"versions":`)
	}
	for _, path := range []string{imagePath + "/v2.0/images", imagePath + "/v2.17/images/" + fixtureImageID} {
		status, _, body := request(t, instance, http.MethodGet, path, "", auth)

		assert.Equal(t, http.StatusOK, status, "%s: %s", path, body)
	}
}
