package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/tests/functional/v2/test_images.py#L2446-L2449
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/common/wsgi.py#L518-L522
func TestImageQueryThatIsNotUTF8IsRefusedWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	namespaces := imagePath + "/v2/metadefs/namespaces"
	status, _, body := request(t, instance, http.MethodPost, namespaces, `{"namespace":"N"}`, auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)

	for _, path := range []string{
		imagesPath + "?name=%FF",
		imagesPath + "?%FF=x",
		imagesPath + "?limit=x&name=%ED%A0%80",
		imagesPath + "/missing/file?prefer=%FF",
		namespaces + "?resource_types=%FF",
		namespaces + "/N?resource_type=%FF",
		namespaces + "/N/objects?marker=%FF",
		namespaces + "/N/tags?marker=%FF",
		namespaces + "/N/properties/P?resource_type=%FF",
	} {
		status, _, body := request(t, instance, http.MethodGet, path, "", auth)

		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", path, body)
		assert.Equal(t, "Error decoding your request. Either the URL or the request body contained characters "+
			"that could not be decoded by Glance", glanceErrorMessage(t, body), path)
	}

	status, _, body = request(t, instance, http.MethodGet, imagesPath+"?name=caf%C3%A9", "", auth)
	assert.Equal(t, http.StatusOK, status, "%s", body)
}
