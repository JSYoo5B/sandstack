package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageRejectedMethodsAndStoreDeletion(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token(), "Accept": "application/json"}
	image := imagesPath + "/" + fixtureImageID
	base := imagePath + "/v2"

	for _, test := range []struct{ method, path, allowed string }{
		{http.MethodPut, imagesPath, "GET, POST"},
		{http.MethodPost, image, "GET, PATCH, DELETE"},
		{http.MethodGet, image + "/import", "POST"},
		{http.MethodGet, image + "/stage", "PUT"},
		{http.MethodPost, image + "/file", "GET, PUT"},
		{http.MethodDelete, image + "/locations", "POST"},
		{http.MethodGet, image + "/tags/a", "PUT, DELETE"},
		{http.MethodPatch, image + "/members", "GET, POST"},
		{http.MethodPost, base + "/info/stores", "GET"},
		{http.MethodPost, base + "/schemas/image", "GET"},
		{http.MethodPatch, base + "/metadefs/namespaces", "GET, POST"},
		{http.MethodPatch, base + "/metadefs/namespaces/n/objects", "GET, POST, DELETE"},
		{http.MethodPost, base + "/metadefs/namespaces/n/objects/o", "GET, PUT, DELETE"},
		{http.MethodPut, base + "/metadefs/namespaces/n/tags", "GET, POST, DELETE"},
		{http.MethodPatch, base + "/metadefs/namespaces/n/tags/t", "GET, POST, PUT, DELETE"},
		{http.MethodPost, base + "/schemas/metadefs/object", "GET"},
		{http.MethodPost, base + "/schemas/metadefs/objects", "GET"},
		{http.MethodPost, base + "/schemas/metadefs/tag", "GET"},
		{http.MethodPost, base + "/schemas/metadefs/tags", "GET"},
		{http.MethodGet, base + "/stores/fast/" + fixtureImageID, "DELETE"},
	} {
		status, headers, body := request(t, instance, test.method, test.path, "", auth)

		require.Equal(t, http.StatusMethodNotAllowed, status, "%s %s: %s", test.method, test.path, body)
		assert.Equal(t, test.allowed, headers.Get("Allow"), test.path)
		assert.Contains(t, string(body), "The method "+test.method+" is not allowed for this resource.")

		status, headers, _ = request(t, instance, test.method, test.path, "", nil)
		assert.Equal(t, http.StatusUnauthorized, status, test.path)
		assert.Empty(t, headers.Get("Allow"))
	}

	for _, test := range []struct{ method, path string }{
		{http.MethodDelete, base + "/stores/fast/" + fixtureImageID},
		{http.MethodPost, image + "/tasks"},
		{http.MethodPost, base + "/info/usage"},
	} {
		status, _, body := request(t, instance, test.method, test.path, "", auth)

		assert.Equal(t, http.StatusNotFound, status, "%s: %s", test.path, body)
		assert.Contains(t, string(body), "The resource could not be found.")
	}
	status, _, body := request(t, instance, http.MethodGet, image, "", auth)
	assert.Equal(t, http.StatusOK, status, "%s", body)
}
