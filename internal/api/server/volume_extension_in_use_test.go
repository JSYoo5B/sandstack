package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_actions.py#L271-L289
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L1554-L1683
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L3036-L3043
func TestGophercloudExtendsInUseVolumeAtMicroversion342(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	storage, err := openstack.NewBlockStorageV3(provider, endpoint)
	require.NoError(t, err)
	compute, err := openstack.NewComputeV2(provider, endpoint)
	require.NoError(t, err)
	ctx := t.Context()
	read := func() *volumes.Volume {
		t.Helper()
		volume, err := volumes.Get(ctx, storage, fixtureVolumeID).Extract()
		require.NoError(t, err)
		return volume
	}
	extend := func(microversion string, size int) error {
		t.Helper()
		storage.Microversion = microversion
		return volumes.ExtendSize(ctx, storage, fixtureVolumeID, volumes.ExtendSizeOpts{NewSize: size}).ExtractErr()
	}
	_, err = volumeattach.Create(ctx, compute, fixtureServerID, volumeattach.CreateOpts{
		VolumeID: fixtureVolumeID,
	}).Extract()
	require.NoError(t, err)
	require.Equal(t, "in-use", read().Status)

	err = extend("3.41", 3)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	assert.Equal(t, "in-use", read().Status)

	err = extend("3.42", 1)

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	assert.Equal(t, "in-use", read().Status)

	require.NoError(t, extend("3.42", 3))
	pending := read()

	assert.Equal(t, "extending", pending.Status)
	assert.Equal(t, 1, pending.Size)

	status, _, body := request(t, instance, http.MethodPut,
		volumeExtensionControl(fixtureVolumeID, "complete-extend"), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	extended := read()

	assert.Equal(t, "in-use", extended.Status)
	assert.Equal(t, 3, extended.Size)
	require.Len(t, extended.Attachments, 1)
	assert.Equal(t, fixtureServerID, extended.Attachments[0].ServerID)
	attachments, err := volumeattach.List(compute, fixtureServerID).AllPages(ctx)
	require.NoError(t, err)
	listed, err := volumeattach.ExtractVolumeAttachments(attachments)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, fixtureVolumeID, listed[0].VolumeID)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_actions.py#L271-L289
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/manager.py#L3019-L3043
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L476-L485
func TestCinderExtendInUseVolumeWire(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	compute, err := openstack.NewComputeV2(provider, endpoint)
	require.NoError(t, err)
	detail := volumePath + "/" + volumeProjectID(t, provider) + "/volumes/" + fixtureVolumeID
	action := detail + "/action"
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	headers := func(version string) map[string]string {
		return map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
	}
	read := func() wireVolume {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, detail, "", headers("3.0"))
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			Volume wireVolume `json:"volume"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response.Volume
	}
	_, err = volumeattach.Create(t.Context(), compute, fixtureServerID, volumeattach.CreateOpts{
		VolumeID: fixtureVolumeID,
	}).Extract()
	require.NoError(t, err)
	attached := read()
	require.Equal(t, "in-use", attached.Status)

	for _, tc := range []struct {
		name    string
		version string
		body    string
		fault   string
	}{
		{
			name: "in-use below 3.42", version: "3.41", body: `{"os-extend":{"new_size":3}}`,
			fault: `{"badRequest":{"code":400,"message":"Volume extension requires the available state."}}`,
		},
		{
			name: "same size at 3.42", version: "3.42", body: `{"os-extend":{"new_size":1}}`,
			fault: `{"badRequest":{"code":400,"message":"The new size must be greater than the current volume size."}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, responseHeaders, body := request(t, instance, http.MethodPost, action, tc.body, headers(tc.version))

			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			requireJSON(t, responseHeaders)
			assert.Equal(t, "volume "+tc.version, responseHeaders.Get("OpenStack-API-Version"))
			assert.JSONEq(t, tc.fault, string(body))
			assert.Equal(t, attached, read())
		})
	}

	status, responseHeaders, body := request(t, instance, http.MethodPost, action,
		`{"os-extend":{"new_size":3}}`, headers("3.42"))

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	assert.Equal(t, "volume 3.42", responseHeaders.Get("OpenStack-API-Version"))
	pending := read()
	assert.Equal(t, "extending", pending.Status)
	assert.Equal(t, 1, pending.Size)
	assert.JSONEq(t, string(attached.Attachments), string(pending.Attachments))

	status, _, body = request(t, instance, http.MethodPut,
		volumeExtensionControl(fixtureVolumeID, "fail-extend"), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	failed := read()

	assert.Equal(t, "error_extending", failed.Status)
	assert.Equal(t, 1, failed.Size)
	status, _, body = request(t, instance, http.MethodDelete, detail, "", headers("3.42"))
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)

	status, _, body = request(t, instance, http.MethodDelete,
		"/_sandstack/volume/volumes/"+fixtureVolumeID+"/fault", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	cleared := read()

	assert.Equal(t, "in-use", cleared.Status)
	assert.Equal(t, 1, cleared.Size)

	status, _, body = request(t, instance, http.MethodPost, action, `{"os-extend":{"new_size":4}}`, headers("3.44"))
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut,
		volumeExtensionControl(fixtureVolumeID, "complete-extend"), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	extended := read()

	assert.Equal(t, "in-use", extended.Status)
	assert.Equal(t, 4, extended.Size)
	assert.JSONEq(t, string(attached.Attachments), string(extended.Attachments))
}
