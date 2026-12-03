package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/backups.py#L37-L61
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/backups.py#L59-L78
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L131-L158
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L191-L202
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L453
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L882-L892
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/backup/api.py#L644-L652
func TestCinderBackupUpdateWire(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	projectID := volumeProjectID(t, provider)
	collection := volumePath + "/" + projectID + "/backups"
	headersAt := func(version string) map[string]string {
		return map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
	}
	fault := func(status int, kind, message string) string {
		data, err := json.Marshal(map[string]map[string]any{kind: {"code": status, "message": message}})
		require.NoError(t, err)
		return string(data)
	}
	status, _, body := request(t, instance, http.MethodPost, collection,
		`{"backup":{"volume_id":"`+fixtureVolumeID+`","name":"nightly","description":"full"}}`, headersAt("3.9"))
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Backup struct {
			ID string `json:"id"`
		} `json:"backup"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	backupPath := collection + "/" + created.Backup.ID
	update := func(version, payload string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodPut, backupPath, payload, headersAt(version))
	}

	for _, version := range []string{"3.0", "3.8"} {
		code, headers, body := update(version, `{"backup":{"name":"x"}}`)

		assert.Equal(t, http.StatusNotFound, code)
		requireJSON(t, headers)
		assert.Equal(t, "volume "+version, headers.Get("OpenStack-API-Version"))
		assert.JSONEq(t, fault(http.StatusNotFound, "itemNotFound", "The resource could not be found."), string(body))
	}

	long := strings.Repeat("a", 256)
	for _, tc := range []struct {
		name    string
		version string
		payload string
		message string
	}{
		{"malformed", "3.9", `{"backup":`, "Malformed request body"},
		{"array body", "3.9", `[]`, "[] is not of type 'object'"},
		{"missing envelope", "3.9", `{"name":"x"}`, "'backup' is a required property"},
		{"extra envelope field", "3.9", `{"backup":{},"x":1}`,
			"Additional properties are not allowed ('x' was unexpected)"},
		{"string backup", "3.9", `{"backup":"x"}`,
			"Invalid input for field/attribute backup. Value: x. 'x' is not of type 'object', 'null'"},
		{"numeric name", "3.9", `{"backup":{"name":1}}`,
			"Invalid input for field/attribute name. Value: 1. 1 is not of type 'string', 'null'"},
		{"long description", "3.9", `{"backup":{"description":"` + long + `"}}`,
			"Invalid input for field/attribute description. Value: " + long + ". '" + long + "' is too long"},
		{"metadata before 3.43", "3.42", `{"backup":{"name":"x","metadata":{}}}`,
			"Invalid input for field/attribute backup. Value: {'name': 'x', 'metadata': {}}. " +
				"Additional properties are not allowed ('metadata' was unexpected)"},
		{"null metadata", "3.43", `{"backup":{"metadata":null}}`,
			"Invalid input for field/attribute metadata. Value: None. None is not of type 'object'"},
		{"numeric metadata value", "3.43", `{"backup":{"metadata":{"k":1}}}`,
			"Invalid input for field/attribute k. Value: 1. 1 is not of type 'string'"},
		{"invalid metadata key", "3.43", `{"backup":{"metadata":{"bad!":"v"}}}`,
			"Invalid input for field/attribute metadata. Value: {'bad!': 'v'}. " +
				"Additional properties are not allowed ('bad!' was unexpected)"},
		{"unknown field", "3.43", `{"backup":{"size":1}}`,
			"Invalid input for field/attribute backup. Value: {'size': 1}. " +
				"Additional properties are not allowed ('size' was unexpected)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, headers, body := update(tc.version, tc.payload)

			assert.Equal(t, http.StatusBadRequest, code)
			requireJSON(t, headers)
			assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest", tc.message), string(body))
		})
	}

	code, _, body := update("3.9", `{"backup":null}`)
	assert.Equal(t, http.StatusInternalServerError, code, "%s", body)
	code, _, body = request(t, instance, http.MethodPut, collection+"/"+missingVolumeMarker,
		`{"backup":{"name":"x"}}`, headersAt("3.9"))
	assert.Equal(t, http.StatusNotFound, code)
	assert.JSONEq(t, fault(http.StatusNotFound, "itemNotFound",
		"Backup "+missingVolumeMarker+" could not be found."), string(body))

	code, headers, body := update("3.9", `{"backup":{"name":"  weekly  ","description":null}}`)
	require.Equal(t, http.StatusOK, code, "%s", body)
	requireJSON(t, headers)
	var summary map[string]map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &summary))
	shownAt := func(version string) map[string]json.RawMessage {
		t.Helper()
		code, _, body := request(t, instance, http.MethodGet, backupPath, "", headersAt(version))
		require.Equal(t, http.StatusOK, code, "%s", body)
		var shown map[string]map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &shown))
		return shown["backup"]
	}
	beforeMetadata := shownAt("3.42")

	assert.Len(t, summary["backup"], 3)
	assert.JSONEq(t, `"`+created.Backup.ID+`"`, string(summary["backup"]["id"]))
	assert.JSONEq(t, `"weekly"`, string(summary["backup"]["name"]))
	assert.Contains(t, summary["backup"], "links")
	assert.JSONEq(t, `"weekly"`, string(beforeMetadata["name"]))
	assert.JSONEq(t, `null`, string(beforeMetadata["description"]))
	assert.JSONEq(t, `"creating"`, string(beforeMetadata["status"]))
	assert.NotContains(t, beforeMetadata, "metadata")
	assert.JSONEq(t, `{}`, string(shownAt("3.43")["metadata"]))

	code, _, body = update("3.43", `{"backup":{"metadata":{"tier":"gold","owner":"ops"}}}`)
	require.Equal(t, http.StatusOK, code, "%s", body)
	code, _, body = update("3.43", `{"backup":{"metadata":{"tier":"silver"}}}`)
	require.Equal(t, http.StatusOK, code, "%s", body)
	listAt := func(path, version string) map[string]json.RawMessage {
		t.Helper()
		code, _, body := request(t, instance, http.MethodGet, path, "", headersAt(version))
		require.Equal(t, http.StatusOK, code, "%s", body)
		var listed struct {
			Backups []map[string]json.RawMessage `json:"backups"`
		}
		require.NoError(t, json.Unmarshal(body, &listed))
		require.Len(t, listed.Backups, 1)
		return listed.Backups[0]
	}

	assert.JSONEq(t, `{"tier":"silver"}`, string(shownAt("3.44")["metadata"]))
	assert.JSONEq(t, `{"tier":"silver"}`, string(listAt(collection+"/detail", "3.43")["metadata"]))
	assert.NotContains(t, listAt(collection+"/detail", "3.42"), "metadata")
	assert.NotContains(t, listAt(collection, "3.43"), "metadata")
	assert.JSONEq(t, `"weekly"`, string(shownAt("3.43")["name"]))
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/backups.py#L145-L202
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/backups.py#L25-L51
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L150-L158
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L201-L202
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/backup/api.py#L330-L346
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/backups.py#L24-L40
func TestCinderBackupCreateMetadataWire(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	collection := volumePath + "/" + volumeProjectID(t, provider) + "/backups"
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	headersAt := func(version string) map[string]string {
		return map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
	}
	create := func(version, metadata string) (int, string, []byte) {
		t.Helper()
		payload := `{"backup":{"volume_id":"` + fixtureVolumeID + `","metadata":` + metadata + `}}`
		code, _, body := request(t, instance, http.MethodPost, collection, payload, headersAt(version))
		var created struct {
			Backup struct {
				ID string `json:"id"`
			} `json:"backup"`
		}
		if code == http.StatusAccepted {
			require.NoError(t, json.Unmarshal(body, &created))
			status, _, controlBody := request(t, instance, http.MethodPut,
				backupControlPath(created.Backup.ID, "complete-create"), "", admin)
			require.Equal(t, http.StatusNoContent, status, "%s", controlBody)
		}
		return code, created.Backup.ID, body
	}
	metadataOf := func(id string) string {
		t.Helper()
		code, _, body := request(t, instance, http.MethodGet, collection+"/"+id, "", headersAt("3.43"))
		require.Equal(t, http.StatusOK, code, "%s", body)
		var shown map[string]map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &shown))
		return string(shown["backup"]["metadata"])
	}

	olderCode, _, olderBody := create("3.42", `{"tier":"gold"}`)
	numericCode, _, numericBody := create("3.43", `{"k":1}`)
	keyCode, _, keyBody := create("3.43", `{"bad!":"v"}`)
	listCode, _, listBody := create("3.43", `["tier"]`)

	assert.Equal(t, http.StatusBadRequest, olderCode, "%s", olderBody)
	assert.Equal(t, http.StatusBadRequest, numericCode)
	assert.Contains(t, string(numericBody), "Invalid input for field/attribute k. Value: 1. 1 is not of type 'string'")
	assert.Equal(t, http.StatusBadRequest, keyCode)
	assert.Contains(t, string(keyBody), "Additional properties are not allowed ('bad!' was unexpected)")
	assert.Equal(t, http.StatusBadRequest, listCode)
	assert.Contains(t, string(listBody), "['tier'] is not of type 'object', 'null'")

	nullCode, nullID, nullBody := create("3.43", `null`)
	setCode, setID, setBody := create("3.43", `{"tier":"gold","a b:c.d/e_f-g":"ok"}`)
	require.Equal(t, http.StatusAccepted, nullCode, "%s", nullBody)
	require.Equal(t, http.StatusAccepted, setCode, "%s", setBody)

	assert.JSONEq(t, `{}`, metadataOf(nullID))
	assert.JSONEq(t, `{"tier":"gold","a b:c.d/e_f-g":"ok"}`, metadataOf(setID))
}
