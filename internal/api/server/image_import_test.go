package server_test

import (
	"bytes"
	"crypto/md5"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imagedata"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/imageimport"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const importInfoPath = "/image/v2/info/import"

func TestGophercloudStagesAndImportsGlanceImage(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewImageV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	payload := qcow2Bytes(0x51, 0x46, 0x49, 0xfb, 0, 0xff, 0x10, 0x80, 0x7f, 0x01)

	info, err := imageimport.Get(ctx, client).Extract()
	require.NoError(t, err)
	assert.Equal(t, imageimport.ImportMethods{
		Description: "Import methods available.",
		Type:        "array",
		Value:       []string{string(imageimport.GlanceDirectMethod)},
	}, info.ImportMethods)

	created, err := images.Create(ctx, client, images.CreateOpts{
		Name: "imported SDK image", DiskFormat: "qcow2", ContainerFormat: "bare",
	}).Extract()
	require.NoError(t, err)
	assert.Equal(t, []string{"glance-direct"}, created.OpenStackImageImportMethods)

	require.NoError(t, imagedata.Stage(ctx, client, created.ID, bytes.NewReader(payload)).ExtractErr())
	staged, err := images.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, images.ImageStatusUploading, staged.Status)
	assert.EqualValues(t, len(payload), staged.SizeBytes)
	assert.Empty(t, staged.Checksum)
	assert.Equal(t, map[string]any{"os_hash_algo": nil, "os_hash_value": nil}, staged.Properties)

	require.NoError(t, imageimport.Create(ctx, client, created.ID, imageimport.CreateOpts{
		Name: imageimport.GlanceDirectMethod,
	}).ExtractErr())
	active, err := images.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	reader, err := imagedata.Download(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	downloaded, err := io.ReadAll(reader)
	closeErr := reader.Close()
	require.NoError(t, err)
	require.NoError(t, closeErr)

	assert.Equal(t, images.ImageStatusActive, active.Status)
	assert.EqualValues(t, len(payload), active.SizeBytes)
	assert.Equal(t, fmt.Sprintf("%x", md5.Sum(payload)), active.Checksum)
	assert.Equal(t, map[string]any{
		"os_hash_algo":                  "sha512",
		"os_hash_value":                 fmt.Sprintf("%x", sha512.Sum512(payload)),
		"os_glance_importing_to_stores": "",
		"os_glance_failed_import":       "",
	}, active.Properties)
	assert.Equal(t, payload, downloaded)
}

func TestGlanceImageImportWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	ownFixtureImage(t, instance)
	owner := authenticate(t, instance)
	other := authenticateSecond(t, instance)
	auth := map[string]string{"X-Auth-Token": owner.Token()}
	otherAuth := map[string]string{"X-Auth-Token": other.Token()}
	create := func(body string) string {
		t.Helper()
		status, headers, data := request(t, instance, http.MethodPost, imagesPath, body, auth)
		require.Equal(t, http.StatusCreated, status, "%s", data)
		require.Equal(t, "glance-direct", headers.Get("OpenStack-image-import-methods"))
		var image struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(data, &image))
		return imagesPath + "/" + image.ID
	}
	stage := func(path, contentType string, headers map[string]string) (int, string) {
		t.Helper()
		merged := map[string]string{"Content-Type": contentType}
		for name, value := range headers {
			merged[name] = value
		}
		status, _, body := request(t, instance, http.MethodPut, path+"/stage", qcow2Text("staged"), merged)
		return status, string(body)
	}
	importImage := func(path, body string, headers map[string]string) (int, string) {
		t.Helper()
		status, _, data := request(t, instance, http.MethodPost, path+"/import", body, headers)
		return status, string(data)
	}
	const binary = "application/octet-stream"
	const glanceDirect = `{"method":{"name":"glance-direct"}}`
	formatted := create(`{"name":"wire import","container_format":"bare","disk_format":"qcow2","visibility":"community"}`)
	noFormats := create(`{"name":"wire import without formats"}`)
	private := create(`{"name":"private import","visibility":"private","container_format":"bare","disk_format":"qcow2"}`)
	const missing = imagesPath + "/00000000-0000-4000-8000-000000000000"

	status, _, body := request(t, instance, http.MethodGet, importInfoPath, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"import-methods":{"description":"Import methods available.",
		"type":"array","value":["glance-direct"]}}`, string(body))

	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/images.py#L333-L387
	for _, test := range []struct {
		name    string
		path    string
		body    string
		headers map[string]string
		status  int
		message string
	}{
		{"missing body", formatted, "", auth, http.StatusBadRequest, "Body expected in request."},
		{"malformed body", formatted, `{`, auth, http.StatusBadRequest, "Malformed JSON in request body."},
		{"missing method", formatted, `{}`, auth, http.StatusBadRequest, "Import request requires a 'method' field."},
		{"missing name", formatted, `{"method":{}}`, auth, http.StatusBadRequest, "Import request requires a 'name' field."},
		{"web download", formatted, `{"method":{"name":"web-download","uri":"http://example.com"}}`, auth,
			http.StatusBadRequest, "Unknown import method name 'web-download'."},
		{"copy image", formatted, `{"method":{"name":"copy-image"}}`, auth,
			http.StatusBadRequest, "Unknown import method name 'copy-image'."},
		{"all stores must succeed type", formatted,
			`{"method":{"name":"glance-direct"},"all_stores_must_succeed":"no"}`, auth,
			http.StatusBadRequest, "'all_stores_must_succeed' must be boolean value only"},
		{"all stores type", formatted, `{"method":{"name":"glance-direct"},"all_stores":1}`, auth,
			http.StatusBadRequest, "'all_stores' must be boolean value only"},
		{"missing image", missing, glanceDirect, auth,
			http.StatusNotFound, "No image found with ID 00000000-0000-4000-8000-000000000000"},
		{"queued image", formatted, glanceDirect, auth,
			http.StatusConflict, "Image needs to be staged before 'glance-direct' method can be used"},
		{"active image", imagesPath + "/" + fixtureImageID, glanceDirect, auth,
			http.StatusConflict, "Image with status active cannot be target for import"},
		{"hidden image", private, glanceDirect, otherAuth,
			http.StatusNotFound, "No image found with ID " + private[len(imagesPath)+1:]},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := importImage(test.path, test.body, test.headers)

			assert.Equal(t, test.status, status, "%s", body)
			assert.Equal(t, test.message, glanceErrorMessage(t, []byte(body)))
		})
	}

	// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/api/v2/image_data.py#L341-L483
	for _, test := range []struct {
		name        string
		path        string
		contentType string
		headers     map[string]string
		status      int
		message     string
	}{
		{"wrong media type", formatted, "text/plain", auth,
			http.StatusUnsupportedMediaType, "Invalid content type text/plain"},
		{"missing image", missing, binary, auth,
			http.StatusNotFound, "No image found with ID 00000000-0000-4000-8000-000000000000"},
		{"non-owner", formatted, binary, otherAuth,
			http.StatusForbidden, "You are not authorized to complete modify_image action."},
		{"active image", imagesPath + "/" + fixtureImageID, binary, auth,
			http.StatusConflict, "Image status transition from active to uploading is not allowed"},
	} {
		t.Run("stage "+test.name, func(t *testing.T) {
			status, body := stage(test.path, test.contentType, test.headers)

			assert.Equal(t, test.status, status, "%s", body)
			if status == http.StatusUnsupportedMediaType {
				assert.Equal(t, test.message, glanceUnsupportedMediaDetail(t, test.contentType, []byte(body)))
			} else {
				assert.Equal(t, test.message, glanceErrorMessage(t, []byte(body)))
			}
		})
	}
	status, _, body = request(t, instance, http.MethodPut, formatted+"/stage", "", auth)
	assert.Equal(t, http.StatusUnsupportedMediaType, status, "%s", body)
	assert.Equal(t, "Invalid content type None", glanceUnsupportedMediaDetail(t, "${CONTENT_TYPE}", body))

	status, text := stage(formatted, binary, auth)
	require.Equal(t, http.StatusNoContent, status, "%s", text)
	assert.Empty(t, text)
	status, _, body = request(t, instance, http.MethodGet, formatted+"/file", "", auth)
	assert.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	status, text = stage(formatted, binary, auth)
	assert.Equal(t, http.StatusConflict, status, "%s", text)
	assert.Equal(t, "Image status transition from uploading to uploading is not allowed", glanceErrorMessage(t, []byte(text)))
	status, text = importImage(formatted, glanceDirect, otherAuth)
	assert.Equal(t, http.StatusForbidden, status, "%s", text)
	assert.Equal(t, "You are not authorized to complete modify_image action.", glanceErrorMessage(t, []byte(text)))
	status, text = importImage(formatted, `{"method":{"name":"glance-direct"},"all_stores_must_succeed":false}`, auth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", text)
	assert.Equal(t, "All_stores_must_succeed can only be set with enabled_backends None", glanceErrorMessage(t, []byte(text)))

	status, text = stage(noFormats, binary, auth)
	require.Equal(t, http.StatusNoContent, status, "%s", text)
	status, text = importImage(noFormats, glanceDirect, auth)
	assert.Equal(t, http.StatusConflict, status, "%s", text)
	assert.Equal(t, "'container_format' needs to be set before import", glanceErrorMessage(t, []byte(text)))

	status, text = importImage(formatted, `{"method":{"name":"glance-direct"},"stores":["unknown"],"all_stores":true}`, auth)
	require.Equal(t, http.StatusAccepted, status, "%s", text)
	assert.Empty(t, text)
	status, _, body = request(t, instance, http.MethodGet, formatted, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var image map[string]any
	require.NoError(t, json.Unmarshal(body, &image))
	assert.Equal(t, "active", image["status"])
	assert.EqualValues(t, len(qcow2Text("staged")), image["size"])
	assert.Equal(t, fmt.Sprintf("%x", md5.Sum([]byte(qcow2Text("staged")))), image["checksum"])
	assert.Equal(t, "sha512", image["os_hash_algo"])
	assert.Equal(t, fmt.Sprintf("%x", sha512.Sum512([]byte(qcow2Text("staged")))), image["os_hash_value"])
	assert.Equal(t, "", image["os_glance_importing_to_stores"])
	assert.Equal(t, "", image["os_glance_failed_import"])
	status, text = importImage(formatted, glanceDirect, auth)
	assert.Equal(t, http.StatusConflict, status, "%s", text)
	assert.Equal(t, "Image with status active cannot be target for import", glanceErrorMessage(t, []byte(text)))
}
