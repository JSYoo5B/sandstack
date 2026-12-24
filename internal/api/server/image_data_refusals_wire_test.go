package server_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/image_data.py#L276-L281
func TestImageUploadAboveLimitWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	created, err := images.Create(t.Context(), client, images.CreateOpts{
		Name: "too large", DiskFormat: "raw", ContainerFormat: "bare",
	}).Extract()
	require.NoError(t, err)
	oversized := strings.Repeat("x", (16<<20)+1)
	const message = "The incoming image is too large: The provided image is too large."

	for name, length := range map[string]int64{"declared length": int64(len(oversized)), "chunked": -1} {
		t.Run(name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPut,
				instance.URL+imagesPath+"/"+created.ID+"/file", io.NopCloser(strings.NewReader(oversized)))
			require.NoError(t, err)
			req.ContentLength = length
			req.Header.Set("X-Auth-Token", provider.Token())
			req.Header.Set("Content-Type", "application/octet-stream")

			response, err := instance.Client().Do(req)
			require.NoError(t, err)
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			require.NoError(t, err)

			require.Equal(t, http.StatusRequestEntityTooLarge, response.StatusCode, "%s", body)
			assert.Equal(t, message, glanceErrorMessage(t, body))
		})
	}

	err = imagedata.Upload(t.Context(), client, created.ID, strings.NewReader(oversized)).ExtractErr()

	var unexpected gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &unexpected)
	assert.Equal(t, http.StatusRequestEntityTooLarge, unexpected.Actual)
	assert.Contains(t, string(unexpected.Body), message)
	detail, err := images.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, images.ImageStatusQueued, detail.Status)
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/router.py#L455-L463
func TestImageStoreTemporaryURLWithoutStoresWire(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}
	const path = imagePath + "/v2/stores/default/" + fixtureImageID + "/tempurl"

	for _, tc := range []struct {
		method, body   string
		status         int
		message, allow string
	}{
		{http.MethodGet, "", http.StatusNotFound, "The resource could not be found.", ""},
		{http.MethodGet, "{}", http.StatusBadRequest, "A body is not expected with this request.", ""},
		{http.MethodPost, "", http.StatusMethodNotAllowed, "", "GET"},
		{http.MethodPut, "", http.StatusMethodNotAllowed, "", "GET"},
		{http.MethodPatch, "", http.StatusMethodNotAllowed, "", "GET"},
		{http.MethodDelete, "", http.StatusMethodNotAllowed, "", "GET"},
		{http.MethodHead, "", http.StatusMethodNotAllowed, "", "GET"},
	} {
		status, headers, body := request(t, instance, tc.method, path, tc.body, auth)

		assert.Equal(t, tc.status, status, "%s: %s", tc.method, body)
		assert.Equal(t, tc.allow, headers.Get("Allow"), tc.method)
		if tc.message != "" {
			assert.Equal(t, tc.message, glanceErrorMessage(t, body), tc.method)
		}
	}
	status, _, _ := request(t, instance, http.MethodGet, path, "", nil)
	assert.Equal(t, http.StatusUnauthorized, status)
}
