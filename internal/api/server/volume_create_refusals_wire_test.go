package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L271-L272
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/flows/api/create_volume.py#L85-L232
func TestCinderVolumeCreateRefusalOrderWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	projectID := volumeProjectID(t, provider)
	post := func(path, body string) (int, []byte) {
		status, _, data := request(t, instance, http.MethodPost, "/volume/v3/"+projectID+path, body, auth)
		return status, data
	}
	identifier := func(status int, data []byte, field string) string {
		require.Less(t, status, http.StatusMultipleChoices, "%s", data)
		var decoded map[string]map[string]any
		require.NoError(t, json.Unmarshal(data, &decoded))
		return decoded[field]["id"].(string)
	}
	refused := func(body, message string) {
		status, data := post("/volumes", body)
		assert.Equal(t, http.StatusBadRequest, status, "%s", data)
		assert.JSONEq(t, `{"badRequest":{"code":400,"message":`+jsonString(t, message)+`}}`, string(data))
	}

	elevated := map[string]string{"X-Auth-Token": computeRoleToken(t, instance, projectID, "admin")}
	status, _, data := request(t, instance, http.MethodPost, "/volume/v3/"+projectID+"/types",
		`{"volume_type":{"name":"sized","extra_specs":`+
			`{"provisioning:min_vol_size":"5","multiattach":"<is> True"}}}`, elevated)
	typeID := identifier(status, data, "volume_type")
	status, _, data = request(t, instance, http.MethodPost, "/volume/v3/"+projectID+"/types/"+typeID+"/encryption",
		`{"encryption":{"provider":"luks","control_location":"front-end","key_size":"256"}}`, elevated)
	require.Equal(t, http.StatusOK, status, "%s", data)

	refused(`{"volume":{"size":1,"volume_type":"sized"}}`,
		"Invalid input received: Specified volume size of '1' is less than the minimum required size of '5' "+
			"for volume type 'sized'.")
	refused(`{"volume":{"size":5,"volume_type":"sized"}}`, "Invalid encryption spec")

	status, data = post("/volumes", `{"volume":{"size":2}}`)
	sourceID := identifier(status, data, "volume")
	refused(`{"volume":{"source_volid":"`+sourceID+`"}}`,
		"Invalid volume: Originating source volume status must be one of 'available, in-use' values")
	status, _, data = request(t, instance, http.MethodPut, volumeCompleteCreatePath(sourceID), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	refused(`{"volume":{"source_volid":"`+sourceID+`","size":1}}`,
		"Invalid input received: Volume size '1'GB cannot be smaller than original volume size  2GB. "+
			"They must be >= original volume size.")
	status, data = post("/snapshots", `{"snapshot":{"volume_id":"`+sourceID+`"}}`)
	snapshotID := identifier(status, data, "snapshot")
	refused(`{"volume":{"snapshot_id":"`+snapshotID+`"}}`,
		"Invalid snapshot: Originating snapshot status must be one of 'available' values")
}
