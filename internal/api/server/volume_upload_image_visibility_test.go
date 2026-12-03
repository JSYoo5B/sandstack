package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

const uploadPublicRefusal = `{"forbidden":{"code":403,"message":` +
	`"Policy doesn't allow volume_extension:volume_actions:upload_public to be performed."}}`

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_actions.py#L199-L269
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volume_actions.py#L187-L192
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/volume_actions.py#L197-L207
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L1534-L1549
func TestGophercloudUploadsVolumeImageWithVisibilityAtMicroversion31(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	storage, err := openstack.NewBlockStorageV3(provider, endpoint)
	require.NoError(t, err)
	imageClient, err := openstack.NewImageV2(provider, endpoint)
	require.NoError(t, err)
	ctx := t.Context()
	upload := func(microversion string, opts volumes.UploadImageOpts) (volumes.VolumeImage, error) {
		t.Helper()
		storage.Microversion = microversion
		return volumes.UploadImage(ctx, storage, fixtureVolumeID, opts).Extract()
	}

	_, err = upload("3.0", volumes.UploadImageOpts{ImageName: "too early", Visibility: "community"})

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	community, err := upload("3.1", volumes.UploadImageOpts{
		ImageName: "community upload", Visibility: "community", Protected: true,
	})

	require.NoError(t, err)
	assert.Equal(t, "community", community.Visibility)
	assert.True(t, community.Protected)
	image, err := images.Get(ctx, imageClient, community.ImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, images.ImageVisibilityCommunity, image.Visibility)
	assert.True(t, image.Protected)
	assert.Equal(t, images.ImageStatusActive, image.Status)

	private, err := upload("3.1", volumes.UploadImageOpts{ImageName: "default upload"})

	require.NoError(t, err)
	assert.Equal(t, "private", private.Visibility)
	assert.False(t, private.Protected)
	image, err = images.Get(ctx, imageClient, private.ImageID).Extract()
	require.NoError(t, err)
	assert.Equal(t, images.ImageVisibilityPrivate, image.Visibility)

	_, err = upload("3.1", volumes.UploadImageOpts{ImageName: "public upload", Visibility: "public"})

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusForbidden), "%v", err)
	storage.Microversion = ""
	volume, err := volumes.Get(ctx, storage, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "available", volume.Status)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_actions.py#L199-L269
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volume_actions.py#L187-L192
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L599-L600
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L1495-L1506
func TestCinderVolumeUploadImageVisibilityWire(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	collection := volumePath + "/" + volumeProjectID(t, provider) + "/volumes"
	action := collection + "/" + fixtureVolumeID + "/action"
	headers := func(version string) map[string]string {
		return map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
	}
	listImages := func() []string {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, imagesPath, "", headers("3.0"))
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			Images []struct {
				ID string `json:"id"`
			} `json:"images"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		ids := make([]string, 0, len(response.Images))
		for _, image := range response.Images {
			ids = append(ids, image.ID)
		}
		return ids
	}
	status, _, body := request(t, instance, http.MethodPost, collection, `{"volume":{"size":1}}`, headers("3.0"))
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var creating struct {
		Volume wireVolume `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(body, &creating))
	baselineImages := listImages()

	for _, tc := range []struct {
		name    string
		version string
		path    string
		body    string
		status  int
		fault   string
	}{
		{
			name: "visibility at 3.0", version: "3.0", path: action, status: http.StatusBadRequest,
			body: `{"os-volume_upload_image":{"image_name":"i","visibility":"private"}}`,
		},
		{
			name: "protected at 3.0", version: "3.0", path: action, status: http.StatusBadRequest,
			body: `{"os-volume_upload_image":{"image_name":"i","protected":true}}`,
		},
		{
			name: "public at 3.0", version: "3.0", path: action, status: http.StatusBadRequest,
			body: `{"os-volume_upload_image":{"image_name":"i","visibility":"public"}}`,
		},
		{
			name: "unknown visibility", version: "3.1", path: action, status: http.StatusBadRequest,
			body: `{"os-volume_upload_image":{"image_name":"i","visibility":"everyone"}}`,
		},
		{
			name: "null visibility", version: "3.1", path: action, status: http.StatusBadRequest,
			body: `{"os-volume_upload_image":{"image_name":"i","visibility":null}}`,
		},
		{
			name: "invalid protected", version: "3.1", path: action, status: http.StatusBadRequest,
			body: `{"os-volume_upload_image":{"image_name":"i","protected":"maybe"}}`,
		},
		{
			name: "public with invalid protected", version: "3.1", path: action, status: http.StatusBadRequest,
			body: `{"os-volume_upload_image":{"image_name":"i","visibility":"public","protected":"maybe"}}`,
		},
		{
			name: "public on missing volume", version: "3.1", status: http.StatusNotFound,
			path:  collection + "/" + missingVolumeMarker + "/action",
			body:  `{"os-volume_upload_image":{"image_name":"i","visibility":"public"}}`,
			fault: `{"itemNotFound":{"code":404,"message":"The volume could not be found."}}`,
		},
		{
			name: "public on available volume", version: "3.1", path: action, status: http.StatusForbidden,
			body:  `{"os-volume_upload_image":{"image_name":"i","visibility":"public"}}`,
			fault: uploadPublicRefusal,
		},
		{
			name: "public on creating volume", version: "3.44", status: http.StatusForbidden,
			path:  collection + "/" + creating.Volume.ID + "/action",
			body:  `{"os-volume_upload_image":{"image_name":"i","visibility":"public"}}`,
			fault: uploadPublicRefusal,
		},
		{
			name: "private on creating volume", version: "3.1", status: http.StatusBadRequest,
			path: collection + "/" + creating.Volume.ID + "/action",
			body: `{"os-volume_upload_image":{"image_name":"i","visibility":"private"}}`,
			fault: `{"badRequest":{"code":400,"message":"Invalid volume: Volume ` + creating.Volume.ID +
				` status must be available"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, responseHeaders, body := request(t, instance, http.MethodPost, tc.path, tc.body, headers(tc.version))

			assert.Equal(t, tc.status, status, "%s", body)
			requireJSON(t, responseHeaders)
			assert.Equal(t, "volume "+tc.version, responseHeaders.Get("OpenStack-API-Version"))
			if tc.fault != "" {
				assert.JSONEq(t, tc.fault, string(body))
			}
		})
	}
	assert.Equal(t, baselineImages, listImages())

	status, responseHeaders, body := request(t, instance, http.MethodPost, action,
		`{"os-volume_upload_image":{"image_name":"shared upload","visibility":"shared","protected":"yes"}}`,
		headers("3.1"))

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	requireJSON(t, responseHeaders)
	var accepted struct {
		UploadImage map[string]json.RawMessage `json:"os-volume_upload_image"`
	}
	require.NoError(t, json.Unmarshal(body, &accepted))
	assert.JSONEq(t, `"shared"`, string(accepted.UploadImage["visibility"]))
	assert.JSONEq(t, `true`, string(accepted.UploadImage["protected"]))
	var imageID string
	require.NoError(t, json.Unmarshal(accepted.UploadImage["image_id"], &imageID))
	status, _, body = request(t, instance, http.MethodGet, imagesPath+"/"+imageID, "", headers("3.0"))
	require.Equal(t, http.StatusOK, status, "%s", body)
	image := decodeFields(t, body)
	assert.JSONEq(t, `"shared"`, string(image["visibility"]))
	assert.JSONEq(t, `true`, string(image["protected"]))

	status, _, body = request(t, instance, http.MethodPost, action,
		`{"os-volume_upload_image":{"image_name":"private upload"}}`, headers("3.1"))

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	require.NoError(t, json.Unmarshal(body, &accepted))
	assert.JSONEq(t, `"private"`, string(accepted.UploadImage["visibility"]))
	assert.JSONEq(t, `false`, string(accepted.UploadImage["protected"]))
}
