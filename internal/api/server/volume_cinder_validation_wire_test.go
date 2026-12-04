package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type cinderFaultCase struct {
	name, method, path, body string
	status                   int
	message                  string
}

func (c cinderWire) assertFaults(version string, cases []cinderFaultCase) {
	c.t.Helper()
	headers := map[string]string{"OpenStack-API-Version": "volume " + version}
	for key, value := range c.auth {
		headers[key] = value
	}
	for _, step := range cases {
		status, _, body := request(c.t, c.instance, step.method, c.project+step.path, step.body, headers)

		assert.Equal(c.t, step.status, status, "%s: %s", step.name, body)
		var fault map[string]struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		if assert.NoError(c.t, json.Unmarshal(body, &fault), step.name) {
			for _, detail := range fault {
				assert.Equal(c.t, step.message, detail.Message, step.name)
			}
		}
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2960-L3016
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L88-L104
func TestCinderListMarkerAndLimitMessagesWire(t *testing.T) {
	wire := newCinderWire(t)
	const absent = "8d3c9f4e-2b1a-4c5d-9e6f-7a8b9c0d1e2f"

	wire.assertFaults("3.44", []cinderFaultCase{
		{"volume marker", http.MethodGet, "/volumes/detail?marker=" + absent, "",
			http.StatusNotFound, "Volume " + absent + " could not be found."},
		{"snapshot marker", http.MethodGet, "/snapshots?marker=" + absent, "",
			http.StatusNotFound, "Snapshot " + absent + " could not be found."},
		{"snapshot detail marker", http.MethodGet, "/snapshots/detail?marker=" + absent, "",
			http.StatusNotFound, "Snapshot " + absent + " could not be found."},
		{"backup marker", http.MethodGet, "/backups?marker=" + absent, "",
			http.StatusNotFound, "Backup " + absent + " could not be found."},
		{"non-integer limit", http.MethodGet, "/volumes/detail?limit=abc", "",
			http.StatusBadRequest, "limit param must be an integer"},
		{"negative limit", http.MethodGet, "/snapshots?limit=-1", "",
			http.StatusBadRequest, "limit param must be positive"},
		{"unknown sort key", http.MethodGet, "/volumes/detail?sort=unknown_key:asc", "",
			http.StatusBadRequest, "Invalid input received: Invalid sort key"},
	})
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volumes.py
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L346-L474
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L98-L123
func TestCinderVolumeRequestSchemaMessagesWire(t *testing.T) {
	wire := newCinderWire(t)
	volumeID := wire.createAvailableVolume()
	long := strings.Repeat("n", 300)

	wire.assertFaults("3.44", []cinderFaultCase{
		{"missing envelope", http.MethodPost, "/volumes", `{}`,
			http.StatusBadRequest, "'volume' is a required property"},
		{"envelope type", http.MethodPost, "/volumes", `{"volume":"text"}`,
			http.StatusBadRequest, "Invalid input for field/attribute volume. Value: text. 'text' is not of type 'object'"},
		{"top-level property", http.MethodPost, "/volumes", `{"volume":{"size":1},"extra":1}`,
			http.StatusBadRequest, "Additional properties are not allowed ('extra' was unexpected)"},
		{"missing size", http.MethodPost, "/volumes", `{"volume":{}}`, http.StatusBadRequest,
			"The server could not comply with the request since it is either malformed or otherwise incorrect."},
		{"name type", http.MethodPost, "/volumes", `{"volume":{"size":1,"name":5}}`,
			http.StatusBadRequest, "Invalid input for field/attribute name. Value: 5. 5 is not of type 'string', 'null'"},
		{"long name", http.MethodPost, "/volumes", `{"volume":{"size":1,"name":"` + long + `"}}`,
			http.StatusBadRequest, "Invalid input received: name has 300 characters, more than 255."},
		{"metadata value", http.MethodPost, "/volumes", `{"volume":{"size":1,"metadata":{"a":1}}}`,
			http.StatusBadRequest, "Invalid input for field/attribute a. Value: 1. 1 is not of type 'string'"},
		{"snapshot reference", http.MethodPost, "/volumes", `{"volume":{"size":1,"snapshot_id":"nope"}}`,
			http.StatusBadRequest,
			"Invalid input for field/attribute snapshot_id. Value: nope. 'nope' is not valid under any of the given schemas"},
		{"group reference", http.MethodPost, "/volumes", `{"volume":{"size":1,"group_id":5}}`,
			http.StatusBadRequest, "Invalid input for field/attribute group_id. Value: 5. 5 is not of type 'string', 'null'"},
		{"image reference", http.MethodPost, "/volumes", `{"volume":{"size":1,"imageRef":"nope"}}`,
			http.StatusBadRequest, "Invalid image identifier or unable to access requested image."},
		{"availability zone", http.MethodPost, "/volumes", `{"volume":{"size":1,"availability_zone":"elsewhere"}}`,
			http.StatusBadRequest, "Availability zone 'elsewhere' is invalid."},
		{"multiattach", http.MethodPost, "/volumes", `{"volume":{"size":1,"multiattach":true}}`,
			http.StatusBadRequest, "multiattach parameter has been removed. The default behavior is to use " +
				"multiattach enabled volume types. Contact your administrator to create a multiattach enabled " +
				"volume type and use it to create multiattach volumes."},
		{"unknown update field", http.MethodPut, "/volumes/" + volumeID, `{"volume":{"bogus":1}}`,
			http.StatusBadRequest, "Invalid input for field/attribute volume. Value: {'bogus': 1}. " +
				"Additional properties are not allowed ('bogus' was unexpected)"},
		{"long update description", http.MethodPut, "/volumes/" + volumeID,
			`{"volume":{"description":"` + long + `"}}`,
			http.StatusBadRequest, "Invalid input received: description has 300 characters, more than 255."},
		{"metadata envelope", http.MethodPost, "/volumes/" + volumeID + "/metadata", `{"metadata":{"a":"b"},"x":1}`,
			http.StatusBadRequest, "Additional properties are not allowed ('x' was unexpected)"},
		{"metadata item count", http.MethodPut, "/volumes/" + volumeID + "/metadata/a", `{"meta":{"a":"b","c":"d"}}`,
			http.StatusBadRequest,
			"Invalid input for field/attribute meta. Value: {'a': 'b', 'c': 'd'}. {'a': 'b', 'c': 'd'} has too many properties"},
		{"bootable value", http.MethodPost, "/volumes/" + volumeID + "/action", `{"os-set_bootable":{}}`,
			http.StatusBadRequest,
			"Invalid input for field/attribute os-set_bootable. Value: {}. 'bootable' is a required property"},
		{"retype target", http.MethodPost, "/volumes/" + volumeID + "/action", `{"os-retype":{}}`,
			http.StatusBadRequest, "Invalid input for field/attribute os-retype. Value: {}. 'new_type' is a required property"},
		{"upload name", http.MethodPost, "/volumes/" + volumeID + "/action", `{"os-volume_upload_image":{}}`,
			http.StatusBadRequest,
			"Invalid input for field/attribute os-volume_upload_image. Value: {}. 'image_name' is a required property"},
	})

	status, _, body := wire.send(http.MethodPost, "/volumes",
		`{"volume":{"size":1,"display_name":"legacy","bogus":1},"OS-SCH-HNT:scheduler_hints":{}}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created map[string]map[string]any
	require.NoError(t, json.Unmarshal(body, &created))
	assert.Equal(t, "legacy", created["volume"]["name"])
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/snapshots.py
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/snapshot_metadata.py
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volume_transfer.py
func TestCinderSnapshotAndTransferSchemaMessagesWire(t *testing.T) {
	wire := newCinderWire(t)
	volumeID := wire.createAvailableVolume()
	const absent = "8d3c9f4e-2b1a-4c5d-9e6f-7a8b9c0d1e2f"

	wire.assertFaults("3.44", []cinderFaultCase{
		{"snapshot volume", http.MethodPost, "/snapshots", `{"snapshot":{"name":"x"}}`, http.StatusBadRequest,
			"Invalid input for field/attribute snapshot. Value: {'name': 'x'}. 'volume_id' is a required property"},
		{"snapshot force", http.MethodPost, "/snapshots",
			`{"snapshot":{"volume_id":"` + volumeID + `","force":"maybe"}}`, http.StatusBadRequest,
			"Invalid input for field/attribute force. Value: maybe. 'maybe' is not one of [True, 'True', 'TRUE', " +
				"'true', '1', 'ON', 'On', 'on', 'YES', 'Yes', 'yes', 'y', 't', False, 'False', 'FALSE', 'false', " +
				"'0', 'OFF', 'Off', 'off', 'NO', 'No', 'no', 'n', 'f']"},
		{"null snapshot volume", http.MethodPost, "/snapshots", `{"snapshot":{"volume_id":null}}`,
			http.StatusNotFound, "Volume None could not be found."},
		{"empty snapshot update", http.MethodPut, "/snapshots/" + absent, `{"snapshot":{}}`, http.StatusBadRequest,
			"Invalid input for field/attribute snapshot. Value: {}. {} is not valid under any of the given schemas"},
		{"transfer volume", http.MethodPost, "/os-volume-transfer", `{"transfer":{"volume_id":"nope"}}`,
			http.StatusBadRequest, "Invalid input for field/attribute volume_id. Value: nope. 'nope' is not a 'uuid'"},
		{"blank transfer name", http.MethodPost, "/os-volume-transfer",
			`{"transfer":{"volume_id":"` + volumeID + `","name":" "}}`, http.StatusBadRequest,
			"Invalid input for field/attribute name. Value:  . ' ' is not valid under any of the given schemas"},
		{"accept key", http.MethodPost, "/os-volume-transfer/" + absent + "/accept", `{"accept":{}}`,
			http.StatusBadRequest, "Invalid input for field/attribute accept. Value: {}. 'auth_key' is a required property"},
	})

	status, _, body := wire.send(http.MethodPost, "/snapshots",
		`{"snapshot":{"volume_id":"`+volumeID+`","force":"true","display_name":"legacy"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var snapshot map[string]map[string]any
	require.NoError(t, json.Unmarshal(body, &snapshot))
	assert.Equal(t, "legacy", snapshot["snapshot"]["name"])
	snapshotID, _ := snapshot["snapshot"]["id"].(string)

	status, _, body = wire.send(http.MethodPost, "/snapshots/"+snapshotID+"/metadata",
		`{"metadata":{"a":"b"},"ignored":true}`)

	assert.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"metadata":{"a":"b"}}`, string(body))
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/types_extra_specs.py
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L4761-L4771
func TestCinderVolumeTypeExtraSpecsForMembersWire(t *testing.T) {
	wire := newCinderWire(t)
	for _, typeID := range []string{fixtureVolumeTypeID, cinderDefaultVolumeTypeID} {
		status, _, body := wire.send(http.MethodGet, "/types/"+typeID+"/extra_specs", "")

		assert.Equal(t, http.StatusOK, status, "%s", body)
		assert.JSONEq(t, `{"extra_specs":{}}`, string(body))
	}

	wire.assertFaults("3.0", []cinderFaultCase{
		{"absent key", http.MethodGet, "/types/" + cinderDefaultVolumeTypeID + "/extra_specs/volume_backend_name", "",
			http.StatusNotFound,
			"Volume Type " + cinderDefaultVolumeTypeID + " has no extra specs with key volume_backend_name."},
		{"default alias", http.MethodGet, "/types/default/extra_specs", "",
			http.StatusNotFound, "Volume type default could not be found."},
		{"create", http.MethodPost, "/types/" + fixtureVolumeTypeID + "/extra_specs", `{"extra_specs":{"a":"b"}}`,
			http.StatusForbidden, "Policy doesn't allow volume_extension:types_extra_specs:create to be performed."},
	})
}
