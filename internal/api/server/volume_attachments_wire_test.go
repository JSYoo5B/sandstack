package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/attachments.py#L52-L307
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/attachments.py#L25-L73
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/attachments.py#L16-L57
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L453
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L565-L580
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L852-L870
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
func TestCinderAttachmentsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	project := volumePath + "/" + volumeProjectID(t, provider)
	collection := project + "/attachments"
	headersAt := func(version string) map[string]string {
		return map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
	}
	fault := func(status int, kind, message string) string {
		data, err := json.Marshal(map[string]map[string]any{kind: {"code": status, "message": message}})
		require.NoError(t, err)
		return string(data)
	}
	sendAt := func(version, method, path, payload string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, method, path, payload, headersAt(version))
	}
	send := func(method, path, payload string) (int, []byte) {
		t.Helper()
		status, _, body := sendAt("3.44", method, path, payload)
		return status, body
	}
	createAttachment := func(payload string) map[string]any {
		t.Helper()
		status, body := send(http.MethodPost, collection, payload)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var decoded map[string]map[string]any
		require.NoError(t, json.Unmarshal(body, &decoded))
		return decoded["attachment"]
	}
	readVolume := func() map[string]any {
		t.Helper()
		status, body := send(http.MethodGet, project+"/volumes/"+fixtureVolumeID, "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var decoded map[string]map[string]any
		require.NoError(t, json.Unmarshal(body, &decoded))
		return decoded["volume"]
	}

	t.Run("version gates", func(t *testing.T) {
		for _, path := range []string{collection, collection + "/detail", collection + "/missing"} {
			code, headers, body := sendAt("3.26", http.MethodGet, path, "")

			assert.Equal(t, http.StatusNotFound, code, path)
			requireJSON(t, headers)
			assert.Equal(t, "volume 3.26", headers.Get("OpenStack-API-Version"), path)
			assert.JSONEq(t, fault(http.StatusNotFound, "itemNotFound", "The resource could not be found."), string(body))
		}
		code, _, body := sendAt("3.43", http.MethodPost, collection+"/missing/action", `{"os-complete":{}}`)
		assert.Equal(t, http.StatusNotFound, code)
		assert.JSONEq(t, fault(http.StatusNotFound, "itemNotFound", "The resource could not be found."), string(body))
		code, _, body = sendAt("3.43", http.MethodPost, collection+"/missing/action", `{"os-finish":{}}`)
		assert.Equal(t, http.StatusBadRequest, code)
		assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest", "There is no such action: os-finish. "+
			"Verify the request body and Content-Type header and try again."), string(body))
		code, body = send(http.MethodGet, collection+"/summary", "")
		assert.Equal(t, http.StatusNotFound, code)
		assert.JSONEq(t, fault(http.StatusNotFound, "itemNotFound", "The resource could not be found."), string(body))
	})

	t.Run("request validation", func(t *testing.T) {
		volume := `"volume_uuid":"` + fixtureVolumeID + `"`
		for payload, message := range map[string]string{
			`{"attachment":`: "Malformed request body",
			`[]`:             "[] is not of type 'object'",
			`{}`:             "'attachment' is a required property",
			`{"attachment":1}`: "Invalid input for field/attribute attachment. Value: 1. " +
				"1 is not of type 'object'",
			`{"attachment":{"instance_uuid":"abc",` + volume + `}}`: "Invalid input for field/attribute " +
				"instance_uuid. Value: abc. 'abc' is not a 'uuid'",
			`{"attachment":{"instance_uuid":1,` + volume + `}}`: "Invalid input for field/attribute " +
				"instance_uuid. Value: 1. 1 is not of type 'string'",
			`{"attachment":{"connector":[],` + volume + `}}`: "Invalid input for field/attribute connector. " +
				"Value: []. [] is not of type 'object', 'null'",
			`{"attachment":{"volume_uuid":null}}`: "Invalid input for field/attribute volume_uuid. " +
				"Value: None. None is not of type 'string'",
			`{"attachment":{"instance_uuid":"` + legacyInstanceID + `"}}`: "Invalid input for field/attribute " +
				"attachment. Value: {'instance_uuid': '" + legacyInstanceID + "'}. 'volume_uuid' is a required property",
			`{"attachment":{` + volume + `,"mode":"rw"}}`: "Invalid input for field/attribute attachment. " +
				"Value: {'volume_uuid': '" + fixtureVolumeID + "', 'mode': 'rw'}. " +
				"Additional properties are not allowed ('mode' was unexpected)",
			`{"attachment":{` + volume + `},"extra":1}`: "Additional properties are not allowed " +
				"('extra' was unexpected)",
		} {
			code, body := send(http.MethodPost, collection, payload)

			assert.Equal(t, http.StatusBadRequest, code, payload)
			assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest", message), string(body), payload)
		}
		for payload, message := range map[string]string{
			`{"attachment":{}}`: "Invalid input for field/attribute attachment. Value: {}. " +
				"'connector' is a required property",
			`{"attachment":{"connector":null}}`: "Invalid input for field/attribute connector. Value: None. " +
				"None is not of type 'object'",
			`{"attachment":{"connector":{}}}`: "Invalid input for field/attribute connector. Value: {}. " +
				"{} should be non-empty",
			`{"attachment":{"connector":{"host":"h"},"mode":"rw"}}`: "Invalid input for field/attribute " +
				"attachment. Value: {'connector': {'host': 'h'}, 'mode': 'rw'}. " +
				"Additional properties are not allowed ('mode' was unexpected)",
		} {
			code, body := send(http.MethodPut, collection+"/missing", payload)

			assert.Equal(t, http.StatusBadRequest, code, payload)
			assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest", message), string(body), payload)
		}
		for payload, expected := range map[string]struct {
			status  int
			message string
		}{
			``:                     {http.StatusBadRequest, "There is no such action: None. Verify the request body and Content-Type header and try again."},
			`{"os-complete":`:      {http.StatusBadRequest, "Malformed request body"},
			`{"a":1,"b":2}`:        {http.StatusBadRequest, "Malformed request body"},
			`[1,2]`:                {http.StatusBadRequest, "Malformed request body"},
			`["os-complete"]`:      {http.StatusNotFound, "The resource could not be found."},
			`null`:                 {http.StatusNotFound, "The resource could not be found."},
			`{"os-complete":null}`: {http.StatusNotFound, "Volume attachment could not be found with filter: attachment_id = missing."},
		} {
			code, body := send(http.MethodPost, collection+"/missing/action", payload)
			kind := "badRequest"
			if expected.status == http.StatusNotFound {
				kind = "itemNotFound"
			}

			assert.Equal(t, expected.status, code, payload)
			assert.JSONEq(t, fault(expected.status, kind, expected.message), string(body), payload)
		}
	})

	t.Run("missing resources", func(t *testing.T) {
		notFound := fault(http.StatusNotFound, "itemNotFound",
			"Volume attachment could not be found with filter: attachment_id = missing.")
		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			code, body := send(method, collection+"/missing", "")

			assert.Equal(t, http.StatusNotFound, code, method)
			assert.JSONEq(t, notFound, string(body), method)
		}
		code, body := send(http.MethodPut, collection+"/missing", `{"attachment":{"connector":{"host":"h"}}}`)
		assert.Equal(t, http.StatusNotFound, code)
		assert.JSONEq(t, notFound, string(body))
		code, body = send(http.MethodPost, collection, `{"attachment":{"volume_uuid":"`+legacyInstanceID+`"}}`)
		assert.Equal(t, http.StatusNotFound, code)
		assert.JSONEq(t, fault(http.StatusNotFound, "itemNotFound",
			"Volume "+legacyInstanceID+" could not be found."), string(body))
	})

	t.Run("list queries", func(t *testing.T) {
		for query, expected := range map[string]struct {
			version string
			status  int
			message string
		}{
			"?limit=x":                  {"3.44", http.StatusBadRequest, "limit param must be an integer"},
			"?limit=-1":                 {"3.44", http.StatusBadRequest, "limit param must be positive"},
			"?offset=x":                 {"3.44", http.StatusBadRequest, "offset must be an integer"},
			"?sort=id&sort_key=id":      {"3.44", http.StatusBadRequest, "The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used with the 'sort' parameter."},
			"?sort=id:up":               {"3.44", http.StatusBadRequest, "Invalid input received: Unknown sort direction, must be 'desc' or 'asc'."},
			"?sort=status":              {"3.44", http.StatusBadRequest, "Invalid input received: Invalid sort key"},
			"?marker=missing":           {"3.44", http.StatusNotFound, "Volume attachment could not be found with filter: attachment_id = missing."},
			"?foo=1&volume_id=x":        {"3.31", http.StatusBadRequest, "Invalid filters foo are found in query options."},
			"?foo=1&all_tenants=1":      {"3.30", http.StatusOK, ""},
			"?status=reserved&marker=x": {"3.44", http.StatusOK, ""},
			"?all_tenants=1":            {"3.31", http.StatusOK, ""},
			"?with_count=true":          {"3.47", http.StatusBadRequest, "Invalid filters with_count are found in query options."},
		} {
			code, _, body := sendAt(expected.version, http.MethodGet, collection+query, "")

			assert.Equal(t, expected.status, code, query)
			switch expected.status {
			case http.StatusOK:
				assert.JSONEq(t, `{"attachments":[]}`, string(body), query)
			case http.StatusNotFound:
				assert.JSONEq(t, fault(expected.status, "itemNotFound", expected.message), string(body), query)
			default:
				assert.JSONEq(t, fault(expected.status, "badRequest", expected.message), string(body), query)
			}
		}
	})

	t.Run("lifecycle", func(t *testing.T) {
		created := createAttachment(`{"attachment":{"volume_uuid":"` + fixtureVolumeID + `"}}`)
		attachmentID, ok := created["id"].(string)
		require.True(t, ok)
		item := collection + "/" + attachmentID
		reservedVolume := readVolume()
		secondCode, secondBody := send(http.MethodPost, collection, `{"attachment":{"volume_uuid":"`+fixtureVolumeID+`"}}`)
		summaryCode, summary := send(http.MethodGet, collection, "")
		completeCode, completeHeaders, completeBody := sendAt("3.44", http.MethodPost, item+"/action", `{"os-complete":{}}`)
		attachedVolume := readVolume()
		showCode, shown := send(http.MethodGet, item, "")
		deleteCode, deleted := send(http.MethodDelete, item, "")
		availableVolume := readVolume()

		assert.Equal(t, map[string]any{
			"id": attachmentID, "status": "reserved", "instance": nil, "volume_id": fixtureVolumeID,
			"attached_at": "", "detached_at": "", "attach_mode": "null", "connection_info": map[string]any{},
		}, created)
		assert.Equal(t, "reserved", reservedVolume["status"])
		assert.Equal(t, []any{}, reservedVolume["attachments"])
		assert.Equal(t, http.StatusBadRequest, secondCode)
		assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest", "Invalid volume: Volume "+fixtureVolumeID+
			" status must be available or downloading to reserve, but the current status is reserved."), string(secondBody))
		assert.Equal(t, http.StatusOK, summaryCode)
		assert.JSONEq(t, `{"attachments":[{"id":"`+attachmentID+`","status":"reserved","instance":null,"volume_id":"`+
			fixtureVolumeID+`"}]}`, string(summary))
		assert.Equal(t, http.StatusNoContent, completeCode)
		assert.Empty(t, completeBody)
		assert.Equal(t, "volume 3.44", completeHeaders.Get("OpenStack-API-Version"))
		assert.Equal(t, "in-use", attachedVolume["status"])
		assert.Equal(t, []any{map[string]any{
			"id": fixtureVolumeID, "attachment_id": attachmentID, "volume_id": fixtureVolumeID, "server_id": nil,
			"host_name": nil, "device": nil, "attached_at": nil,
		}}, attachedVolume["attachments"])
		assert.Equal(t, http.StatusOK, showCode)
		assert.JSONEq(t, `{"attachment":{"id":"`+attachmentID+`","status":"attached","instance":null,"volume_id":"`+
			fixtureVolumeID+`","attached_at":"","detached_at":"","attach_mode":"null","connection_info":{}}}`, string(shown))
		assert.Equal(t, http.StatusOK, deleteCode)
		assert.JSONEq(t, `{"attachments":[]}`, string(deleted))
		assert.Equal(t, "available", availableVolume["status"])
	})

	t.Run("update with connector", func(t *testing.T) {
		created := createAttachment(`{"attachment":{"volume_uuid":"` + fixtureVolumeID +
			`","instance_uuid":"` + legacyInstanceID + `","connector":{"host":"compute-1","mode":"ro",` +
			`"enforce_multipath":true}}}`)
		attachmentID, ok := created["id"].(string)
		require.True(t, ok)
		item := collection + "/" + attachmentID

		code, shown := send(http.MethodGet, item, "")
		updateCode, updated := send(http.MethodPut, item, `{"attachment":{"connector":{"host":"compute-1","mountpoint":null}}}`)
		_, afterUpdate := send(http.MethodGet, item, "")
		volume := readVolume()
		_, _ = send(http.MethodDelete, item, "")

		connection := map[string]any{
			"driver_volume_type": "sandstack", "volume_id": fixtureVolumeID, "qos_specs": nil, "access_mode": "rw",
			"encrypted": false, "cacheable": false, "attachment_id": attachmentID, "enforce_multipath": true,
		}
		assert.Equal(t, "reserved", created["status"])
		assert.Equal(t, legacyInstanceID, created["instance"])
		assert.Equal(t, "null", created["attach_mode"])
		assert.Equal(t, "", created["attached_at"])
		assert.Equal(t, connection, created["connection_info"])
		assert.Equal(t, http.StatusOK, code)
		var stored map[string]map[string]any
		require.NoError(t, json.Unmarshal(shown, &stored))
		assert.Equal(t, "attaching", stored["attachment"]["status"])
		assert.Equal(t, "null", stored["attachment"]["attach_mode"])
		assert.NotEmpty(t, stored["attachment"]["attached_at"])
		assert.Equal(t, http.StatusOK, updateCode)
		var updatedBody map[string]map[string]any
		require.NoError(t, json.Unmarshal(updated, &updatedBody))
		assert.Equal(t, "attaching", updatedBody["attachment"]["status"])
		connection["enforce_multipath"] = false
		assert.Equal(t, connection, updatedBody["attachment"]["connection_info"])
		var refreshed map[string]map[string]any
		require.NoError(t, json.Unmarshal(afterUpdate, &refreshed))
		assert.Equal(t, "rw", refreshed["attachment"]["attach_mode"])
		assert.Equal(t, "attaching", volume["status"])
		assert.Equal(t, []any{}, volume["attachments"])
	})
}
