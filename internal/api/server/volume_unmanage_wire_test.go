package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const unmanageConflict = "Invalid volume: Volume status must be available or error or error_restoring or " +
	"error_extending or error_managing and must not be migrating, attached, belong to a group, have snapshots, " +
	"awaiting a transfer, or be disassociated from snapshots after volume transfer."

func createCompletedVolume(t *testing.T, f volumePolicyWireFixture) string {
	t.Helper()
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, volumePath+"/"+f.project+"/volumes",
		`{"volume":{"size":1}}`, f.owner, http.StatusAccepted), &created))
	status, _, data := request(t, f.instance, http.MethodPut, volumeCompleteCreatePath(created.Volume.ID), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	return created.Volume.ID
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_unmanage.py#L29-L60
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volume_unmanage.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/manageable_volumes.py#L52-L61
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L417-L519
func TestVolumeUnmanageWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminVolumes := volumePath + "/" + f.adminProject + "/volumes/"
	ownedVolumes := volumePath + "/" + f.project + "/volumes/"
	released := createCompletedVolume(t, f)
	f.send(t, http.MethodPost, volumePath+"/"+f.project+"/snapshots",
		`{"snapshot":{"volume_id":"`+fixtureVolumeID+`"}}`, f.owner, http.StatusAccepted)

	member := f.send(t, http.MethodPost, ownedVolumes+released+"/action", `{"os-unmanage":{}}`,
		f.owner, http.StatusForbidden)
	missing := f.send(t, http.MethodPost, adminVolumes+missingSourceID+"/action", `{"os-unmanage":null}`,
		f.admin, http.StatusNotFound)
	withSnapshot := f.send(t, http.MethodPost, adminVolumes+fixtureVolumeID+"/action", `{"os-unmanage":{}}`,
		f.admin, http.StatusBadRequest)
	status, headers, body := request(t, f.instance, http.MethodPost, adminVolumes+released+"/action",
		`{"os-unmanage":{}}`, f.admin)
	gone := f.send(t, http.MethodGet, ownedVolumes+released, "", f.owner, http.StatusNotFound)

	assertCinderPolicyRefusal(t, member, "volume_extension:volume_unmanage")
	assert.Contains(t, string(missing), "Volume "+missingSourceID+" could not be found.")
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":`+jsonString(t, unmanageConflict)+`}}`,
		string(withSnapshot))
	assert.Equal(t, http.StatusAccepted, status)
	assert.Equal(t, "text/html; charset=UTF-8", headers.Get("Content-Type"))
	assert.Empty(t, body)
	assert.Contains(t, string(gone), "Volume "+released+" could not be found.")
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L779-L788
func TestGophercloudUnmanagesVolume(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	released := createCompletedVolume(t, f)

	require.NoError(t, volumes.Unmanage(t.Context(), client, released).ExtractErr())
	_, err := volumes.Get(t.Context(), client, released).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}
