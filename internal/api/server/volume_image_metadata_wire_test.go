package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_image_metadata.py#L87-L148
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/volume_image_metadata.py
func TestVolumeImageMetadataActionsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	volume := volumePath + "/" + f.project + "/volumes/" + fixtureVolumeID
	action := volume + "/action"
	absent := faultBody("itemNotFound", 404,
		"Glance metadata for volume/snapshot "+fixtureVolumeID+" cannot be found.")
	show := `{"os-show_image_metadata":{}}`

	unpublished := f.send(t, http.MethodPost, action, show, f.owner, http.StatusNotFound)
	unsetAbsent := f.send(t, http.MethodPost, action, `{"os-unset_image_metadata":{"key":"a"}}`,
		f.owner, http.StatusNotFound)
	set := f.send(t, http.MethodPost, action, `{"os-set_image_metadata":{"metadata":{"a":"1","b":"2"}}}`,
		f.owner, http.StatusOK)
	overwritten := f.send(t, http.MethodPost,
		volumePath+"/"+f.adminProject+"/volumes/"+fixtureVolumeID+"/action",
		`{"os-set_image_metadata":{"metadata":{"b":"3"}}}`, f.admin, http.StatusOK)
	refused := f.send(t, http.MethodPost, action, `{"os-set_image_metadata":{"metadata":{}}}`,
		f.reader, http.StatusForbidden)
	missingKey := f.send(t, http.MethodPost, action, `{"os-unset_image_metadata":{"key":"c"}}`,
		f.owner, http.StatusNotFound)
	unset := f.send(t, http.MethodPost, action, `{"os-unset_image_metadata":{"key":"a"}}`,
		f.owner, http.StatusOK)
	detail := f.send(t, http.MethodGet, volume, "", f.owner, http.StatusOK)

	assert.JSONEq(t, absent, string(unpublished))
	assert.JSONEq(t, absent, string(unsetAbsent))
	assert.JSONEq(t, `{"metadata":{"a":"1","b":"2"}}`, string(set))
	assert.JSONEq(t, `{"metadata":{"a":"1","b":"3"}}`, string(overwritten))
	assertCinderPolicyRefusal(t, refused, "volume_extension:volume_image_metadata:set")
	assert.JSONEq(t, absent, string(missingKey))
	assert.Empty(t, unset)
	assert.Contains(t, string(detail), `"volume_image_metadata":{"b":"3"}`)

	administered := volumePath + "/" + f.adminProject + "/volumes/" + fixtureVolumeID + "/action"
	f.send(t, http.MethodPost, administered, `{"os-reset_status":{"status":"maintenance"}}`, f.admin,
		http.StatusAccepted)
	frozenSet := f.send(t, http.MethodPost, action, `{"os-set_image_metadata":{"metadata":{}}}`,
		f.owner, http.StatusBadRequest)
	frozenUnset := f.send(t, http.MethodPost, action, `{"os-unset_image_metadata":{"key":"b"}}`,
		f.owner, http.StatusBadRequest)
	assert.JSONEq(t, cinderBadRequest(
		"Invalid volume: Updating volume metadata is not allowed for volumes in maintenance status."),
		string(frozenSet))
	assert.JSONEq(t, cinderBadRequest(
		"Invalid volume: Deleting volume metadata is not allowed for volumes in maintenance status."),
		string(frozenUnset))

	for _, test := range []struct {
		name, body string
	}{
		{"value type", `{"os-set_image_metadata":{"metadata":{"a":1}}}`},
		{"key characters", `{"os-set_image_metadata":{"metadata":{"a!":"1"}}}`},
		{"missing metadata", `{"os-set_image_metadata":{}}`},
		{"empty key", `{"os-unset_image_metadata":{"key":""}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, http.MethodPost, action, test.body, f.owner, http.StatusBadRequest)

			assert.Contains(t, string(body), `"badRequest"`)
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1274-L1282
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/manager/create_volume.py#L420-L445
func TestVolumeImageMetadataFollowsBootableCopiesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.project + "/volumes"
	action := collection + "/" + fixtureVolumeID + "/action"
	f.send(t, http.MethodPost, action, `{"os-set_image_metadata":{"metadata":{"os_distro":"cirros"}}}`,
		f.owner, http.StatusOK)
	f.send(t, http.MethodPost, action, `{"os-set_bootable":{"bootable":true}}`, f.owner, http.StatusOK)
	snapshot := ownerSnapshot(t, f)
	f.send(t, http.MethodPost, action, `{"os-set_image_metadata":{"metadata":{"os_distro":"changed"}}}`,
		f.owner, http.StatusOK)

	published := func(body string) map[string]string {
		created := f.send(t, http.MethodPost, collection, body, f.owner, http.StatusAccepted)
		id := createdID(t, created, "volume")
		completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+id+"/complete-create")
		var shown struct {
			Metadata map[string]string `json:"metadata"`
		}
		data := f.send(t, http.MethodPost, collection+"/"+id+"/action", `{"os-show_image_metadata":{}}`,
			f.owner, http.StatusOK)
		require.NoError(t, json.Unmarshal(data, &shown))
		return shown.Metadata
	}
	restored := published(fmt.Sprintf(`{"volume":{"snapshot_id":%q}}`, snapshot))
	cloned := published(fmt.Sprintf(`{"volume":{"source_volid":%q}}`, fixtureVolumeID))

	assert.Equal(t, map[string]string{"os_distro": "cirros"}, restored)
	assert.Equal(t, map[string]string{"os_distro": "changed"}, cloned)
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/volumes/requests.go#L594-L624
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1457-L1513
func TestGophercloudVolumeImageMetadataReachesUploadedImage(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owner := ownerVolumeClient(t, f)
	ctx := t.Context()

	require.NoError(t, volumes.SetImageMetadata(ctx, owner, fixtureVolumeID, volumes.ImageMetadataOpts{
		Metadata: map[string]string{"os_distro": "cirros", "os_glance_hidden": "x", "image_id": "custom"},
	}).ExtractErr())
	uploaded, err := volumes.UploadImage(ctx, owner, fixtureVolumeID, volumes.UploadImageOpts{
		ImageName: "with-properties",
	}).Extract()
	require.NoError(t, err)
	status, _, shown := request(t, f.instance, http.MethodGet, "/image/v2/images/"+uploaded.ImageID, "", f.owner)
	require.Equal(t, http.StatusOK, status, "%s", shown)

	assert.Contains(t, string(shown), `"os_distro":"cirros"`)
	assert.NotContains(t, string(shown), "os_glance_hidden")
	assert.NotContains(t, string(shown), `"image_id":"custom"`)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_utils.py#L1149-L1179
func TestVolumeFromImageCapturesImagePropertiesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	status, _, body := request(t, f.instance, http.MethodPatch, "/image/v2/images/"+fixtureImageID,
		`[{"op":"add","path":"/os_distro","value":"cirros"}]`, map[string]string{
			"X-Auth-Token": f.admin["X-Auth-Token"],
			"Content-Type": "application/openstack-images-v2.1-json-patch",
		})
	require.Equal(t, http.StatusOK, status, "%s", body)
	collection := volumePath + "/" + f.project + "/volumes"
	created := f.send(t, http.MethodPost, collection,
		fmt.Sprintf(`{"volume":{"size":1,"imageRef":%q}}`, fixtureImageID), f.owner, http.StatusAccepted)
	id := createdID(t, created, "volume")
	completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+id+"/complete-create")

	shown := f.send(t, http.MethodPost, collection+"/"+id+"/action", `{"os-show_image_metadata":{}}`,
		f.owner, http.StatusOK)

	assert.Contains(t, string(shown), `"os_distro":"cirros"`)
	assert.Contains(t, string(shown), `"image_id":"`+fixtureImageID+`"`)
}
