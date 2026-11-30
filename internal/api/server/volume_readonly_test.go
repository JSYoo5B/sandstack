package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cinderBooleanEnum = "[True, 'True', 'TRUE', 'true', '1', 'ON', 'On', 'on', 'YES', 'Yes', 'yes', 'y', 't', " +
	"False, 'False', 'FALSE', 'false', '0', 'OFF', 'Off', 'off', 'NO', 'No', 'no', 'n', 'f']"

func updateReadOnly(t *testing.T, client *gophercloud.ServiceClient, volumeID string, readOnly bool) error {
	t.Helper()
	body := map[string]any{"os-update_readonly_flag": map[string]any{"readonly": readOnly}}
	_, err := client.Post(t.Context(), client.ServiceURL("volumes", volumeID, "action"), body, nil,
		&gophercloud.RequestOpts{OkCodes: []int{http.StatusAccepted}})
	return err
}

// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/contrib/volume_actions.py#L291-L305
// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/volume/api.py#L1865-L1881
// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/api_utils.py#L87-L134
func TestGophercloudUpdatesVolumeReadOnlyFlag(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	storage, err := openstack.NewBlockStorageV3(provider, endpoint)
	require.NoError(t, err)
	ctx := t.Context()
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	created, err := volumes.Create(ctx, storage, volumes.CreateOpts{
		Name: "readonly volume", Size: 1, Metadata: map[string]string{"owner": "fixture team", "readonly": "user"},
	}, nil).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.ID), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	baseline, err := volumes.Get(ctx, storage, created.ID).Extract()
	require.NoError(t, err)
	listed := func() map[string]string {
		t.Helper()
		pages, err := volumes.List(storage, volumes.ListOpts{}).AllPages(ctx)
		require.NoError(t, err)
		all, err := volumes.ExtractVolumes(pages)
		require.NoError(t, err)
		for _, volume := range all {
			if volume.ID == created.ID {
				return volume.Metadata
			}
		}
		require.FailNow(t, "volume missing from the detailed list")
		return nil
	}

	require.NoError(t, updateReadOnly(t, storage, created.ID, true))
	readOnly, err := volumes.Get(ctx, storage, created.ID).Extract()
	require.NoError(t, err)
	readOnlyList := listed()
	require.NoError(t, updateReadOnly(t, storage, created.ID, false))
	writable, err := volumes.Get(ctx, storage, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"owner": "fixture team", "readonly": "user"}, baseline.Metadata)
	expected := *baseline
	expected.Metadata = map[string]string{"owner": "fixture team", "readonly": "True"}
	assert.Equal(t, &expected, readOnly)
	assert.Equal(t, expected.Metadata, readOnlyList)
	expected.Metadata = map[string]string{"owner": "fixture team", "readonly": "False"}
	assert.Equal(t, &expected, writable)
	status, _, body = request(t, instance, http.MethodGet,
		volumePath+"/"+volumeProjectID(t, provider)+"/volumes/"+created.ID+"/metadata", "",
		map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"metadata":{"owner":"fixture team","readonly":"user"}}`, string(body))
}

// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/schemas/volume_actions.py#L228-L242
// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/validation/parameter_types.py#L137-L143
// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/validation/validators.py#L439-L453
func TestCinderUpdateReadOnlyFlagWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider := authenticate(t, instance)
	second := authenticateSecond(t, instance)
	collection := volumePath + "/" + volumeProjectID(t, provider) + "/volumes"
	auth := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.0"}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	action := collection + "/" + fixtureVolumeID + "/action"
	readFlag := func() string {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, collection+"/"+fixtureVolumeID, "", auth)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var result struct {
			Volume wireVolume `json:"volume"`
		}
		require.NoError(t, json.Unmarshal(body, &result))
		return result.Volume.Metadata["readonly"]
	}
	fault := func(status int, kind, message string) string {
		data, err := json.Marshal(map[string]map[string]any{kind: {"code": status, "message": message}})
		require.NoError(t, err)
		return string(data)
	}

	for _, item := range []struct{ value, want string }{
		{"true", "True"}, {"false", "False"}, {`"YES"`, "True"}, {`"off"`, "False"}, {`"t"`, "True"},
	} {
		payload := fmt.Sprintf(`{"os-update_readonly_flag":{"readonly":%s}}`, item.value)
		status, headers, body := request(t, instance, http.MethodPost, action, payload, auth)

		assert.Equal(t, http.StatusAccepted, status, "%s: %s", payload, body)
		assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
		assert.Empty(t, body)
		assert.Equal(t, item.want, readFlag())
	}

	invalid := map[string]string{
		`{"os-update_readonly_flag":{}}`: "Invalid input for field/attribute os-update_readonly_flag. " +
			"Value: {}. 'readonly' is a required property",
		`{"os-update_readonly_flag":null}`: "Invalid input for field/attribute os-update_readonly_flag. " +
			"Value: None. None is not of type 'object'",
		`{"os-update_readonly_flag":{"readonly":null}}`: "Invalid input for field/attribute readonly. " +
			"Value: None. None is not of type 'boolean', 'string'",
		`{"os-update_readonly_flag":{"readonly":0}}`: "Invalid input for field/attribute readonly. " +
			"Value: 0. 0 is not of type 'boolean', 'string'",
		`{"os-update_readonly_flag":{"readonly":"tRuE"}}`: "Invalid input for field/attribute readonly. " +
			"Value: tRuE. 'tRuE' is not one of " + cinderBooleanEnum,
		`{"os-update_readonly_flag":{"readonly":true,"zone":1,"extra":"x"}}`: "Invalid input for field/attribute " +
			"os-update_readonly_flag. Value: {'readonly': True, 'zone': 1, 'extra': 'x'}. " +
			"Additional properties are not allowed ('extra', 'zone' were unexpected)",
	}
	for payload, message := range invalid {
		status, headers, body := request(t, instance, http.MethodPost, action, payload, auth)

		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", payload, body)
		requireJSON(t, headers)
		assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest", message), string(body), payload)
	}
	assert.Equal(t, "True", readFlag())

	missing := "00000000-0000-0000-0000-000000000000"
	status, _, body := request(t, instance, http.MethodPost, collection+"/"+missing+"/action",
		`{"os-update_readonly_flag":{"readonly":false}}`, auth)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	assert.JSONEq(t, fault(http.StatusNotFound, "itemNotFound", "Volume "+missing+" could not be found."), string(body))
	status, _, body = request(t, instance, http.MethodPost,
		volumePath+"/"+volumeProjectID(t, second)+"/volumes/"+fixtureVolumeID+"/action",
		`{"os-update_readonly_flag":{"readonly":false}}`, map[string]string{"X-Auth-Token": second.Token()})
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	assert.JSONEq(t, fault(http.StatusNotFound, "itemNotFound",
		"Volume "+fixtureVolumeID+" could not be found."), string(body))
	assert.Equal(t, "True", readFlag())

	status, _, body = request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+fixtureVolumeID+"/fault", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, action, `{"os-update_readonly_flag":{"readonly":false}}`, auth)

	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest", "Invalid volume: Volume "+fixtureVolumeID+
		" status must be available to update readonly flag, but current status is: error."), string(body))
	assert.Equal(t, "True", readFlag())
}
