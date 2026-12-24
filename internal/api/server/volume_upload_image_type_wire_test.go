package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L1534-L1543
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/objects/volume.py#L153-L160
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/objects/volume.py#L305-L313
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/objects/volume_type.py#L43-L90
func TestCinderUploadImageVolumeTypeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owned := volumePath + "/" + f.project
	administered := volumePath + "/" + f.adminProject
	create := func(path, body, key string, headers map[string]string, want int) string {
		var created map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, path, body, headers, want), &created))
		var resource struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(created[key], &resource))
		return resource.ID
	}
	typeID := create(administered+"/types",
		`{"volume_type":{"name":"tuned","description":"fast","extra_specs":{`+
			`"vendor:tier":"gold","vendor:note":null,"multiattach":"<is> True"}}}`,
		"volume_type", f.admin, http.StatusOK)
	specsID := create(administered+"/qos-specs", `{"qos_specs":{"name":"limited","total_iops_sec":"100"}}`,
		"qos_specs", f.admin, http.StatusOK)
	f.send(t, http.MethodGet, administered+"/qos-specs/"+specsID+"/associate?vol_type_id="+typeID, "", f.admin,
		http.StatusAccepted)
	volumeID := create(owned+"/volumes", `{"volume":{"size":1,"volume_type":"`+typeID+`"}}`,
		"volume", f.owner, http.StatusAccepted)
	status, _, body := request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+volumeID+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	uploaded := f.send(t, http.MethodPost, owned+"/volumes/"+volumeID+"/action",
		`{"os-volume_upload_image":{"image_name":"tuned"}}`, f.owner, http.StatusAccepted)

	var response struct {
		UploadImage struct {
			VolumeType map[string]any `json:"volume_type"`
		} `json:"os-volume_upload_image"`
	}
	require.NoError(t, json.Unmarshal(uploaded, &response))
	volumeType := response.UploadImage.VolumeType
	for _, column := range []string{"created_at", "updated_at"} {
		assert.Regexp(t, `^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{6}$`, volumeType[column], column)
		delete(volumeType, column)
	}
	described, err := json.Marshal(volumeType)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"id": "`+typeID+`",
		"name": "tuned",
		"description": "fast",
		"is_public": true,
		"extra_specs": {"vendor:tier": "gold", "vendor:note": null, "multiattach": "<is> True"},
		"qos_specs_id": "`+specsID+`",
		"deleted": false,
		"deleted_at": null
	}`, string(described))
}
