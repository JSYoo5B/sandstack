package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L396-L497
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1883-L1901
func TestMemberUseOfPrivateVolumeTypeWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	types := w.project + "/types"
	body := w.asAdmin(http.MethodPost, "/types",
		`{"volume_type":{"name":"hidden","os-volume-type-access:is_public":false}}`, http.StatusOK)
	var created struct {
		VolumeType struct {
			ID string `json:"id"`
		} `json:"volume_type"`
	}
	encoded, err := json.Marshal(body)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &created))
	hidden := created.VolumeType.ID
	missing := "Volume type " + hidden + " could not be found."

	for _, selector := range []string{"hidden", hidden} {
		refused := w.send(w.token, http.MethodPost, w.project+"/volumes",
			`{"volume":{"size":1,"volume_type":"`+selector+`"}}`, http.StatusNotFound)
		assert.Equal(t, missing, refused["itemNotFound"].(map[string]any)["message"], selector)
	}
	w.send(w.token, http.MethodGet, types+"/"+hidden, "", http.StatusNotFound)

	source := w.create(`"size":1`)
	retype := `{"os-retype":{"new_type":"hidden","migration_policy":"never"}}`
	hiddenRetype := w.send(w.token, http.MethodPost, w.project+"/volumes/"+source+"/action", retype,
		http.StatusNotFound)
	assert.Equal(t, missing, hiddenRetype["itemNotFound"].(map[string]any)["message"])
	w.asAdmin(http.MethodPost, "/volumes/"+source+"/action", retype, http.StatusAccepted)
	assert.Equal(t, "hidden", w.volume(source)["volume_type"])

	refused := w.send(w.token, http.MethodPost, w.project+"/volumes",
		`{"volume":{"source_volid":"`+source+`"}}`, http.StatusNotFound)
	assert.Equal(t, missing, refused["itemNotFound"].(map[string]any)["message"])
}

func TestMemberCreatesFromPrivateTypeAfterAccessWithGophercloud(t *testing.T) {
	instance := startCompletingServer(t)
	provider := authenticate(t, instance)
	client := adminVolumeSourceClient(t, instance, provider.Token())
	client.Endpoint = instance.URL + volumePath + "/" + volumeProjectID(t, provider) + "/"
	admin := adminVolumeSourceClient(t, instance, issueAdminToken(t, instance, "").ID)
	private := false
	volumeType, err := volumetypes.Create(t.Context(), admin,
		volumetypes.CreateOpts{Name: "hidden", IsPublic: &private}).Extract()
	require.NoError(t, err)
	opts := volumes.CreateOpts{Size: 1, VolumeType: "hidden"}
	_, refused := volumes.Create(t.Context(), client, opts, nil).Extract()
	require.NoError(t, volumetypes.AddAccess(t.Context(), admin, volumeType.ID,
		volumetypes.AddAccessOpts{Project: volumeProjectID(t, provider)}).ExtractErr())

	volume, err := volumes.Create(t.Context(), client, opts, nil).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(refused, http.StatusNotFound))
	require.NoError(t, err)
	assert.Equal(t, "hidden", volume.VolumeType)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L396-L430
func TestImagePropertyNamesTheVolumeTypeWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	w.createdType("from-image")
	patch := func(operation, value string) {
		status, _, data := request(t, w.instance, http.MethodPatch, "/image/v2/images/"+fixtureImageID,
			`[{"op":"`+operation+`","path":"/cinder_img_volume_type","value":"`+value+`"}]`,
			map[string]string{"X-Auth-Token": w.admin,
				"Content-Type": "application/openstack-images-v2.1-json-patch"})
		require.Equal(t, http.StatusOK, status, "%s", data)
	}
	body := `"size":1,"imageRef":"` + fixtureImageID + `"`
	patch("add", "from-image")

	created := w.create(body)
	patch("replace", "absent")
	refused := w.send(w.token, http.MethodPost, w.project+"/volumes", `{"volume":{`+body+`}}`,
		http.StatusNotFound)

	assert.Equal(t, "from-image", w.volume(created)["volume_type"])
	assert.Equal(t, "Volume type with name absent could not be found.",
		refused["itemNotFound"].(map[string]any)["message"])
}
