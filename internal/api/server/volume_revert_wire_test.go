package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apivolume "github.com/JSYoo5B/sandstack/internal/api/volume"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L247-L279
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volumes.py#L126-L141
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L439-L453
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L390-L415
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
func TestCinderRevertActionWire(t *testing.T) {
	instance := startServerWithVolumeMaxVersion(t, apivolume.Version{Major: 3, Minor: 44})
	provider := authenticate(t, instance)
	project := volumePath + "/" + volumeProjectID(t, provider)
	collection := project + "/volumes"
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	headersAt := func(version string) map[string]string {
		return map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
	}
	fault := func(status int, kind, message string) string {
		data, err := json.Marshal(map[string]map[string]any{kind: {"code": status, "message": message}})
		require.NoError(t, err)
		return string(data)
	}
	control := func(method, path string) {
		t.Helper()
		status, _, body := request(t, instance, method, "/_sandstack/volume"+path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	revertAt := func(version, volumeID, payload string) (int, http.Header, []byte) {
		t.Helper()
		return request(t, instance, http.MethodPost, collection+"/"+volumeID+"/action", payload, headersAt(version))
	}
	revert := func(volumeID, payload string) (int, http.Header, []byte) {
		t.Helper()
		return revertAt("3.40", volumeID, payload)
	}
	create := func(path, payload, key string) string {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPost, project+path, payload, headersAt("3.40"))
		require.Equal(t, http.StatusAccepted, status, "%s", body)
		var decoded map[string]struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(body, &decoded))
		require.NotEmpty(t, decoded[key].ID)
		return decoded[key].ID
	}
	status := func(path, key string) string {
		t.Helper()
		code, _, body := request(t, instance, http.MethodGet, project+path, "", headersAt("3.40"))
		require.Equal(t, http.StatusOK, code, "%s", body)
		var decoded map[string]struct {
			Status string `json:"status"`
		}
		require.NoError(t, json.Unmarshal(body, &decoded))
		return decoded[key].Status
	}

	t.Run("version and validation", func(t *testing.T) {
		code, headers, body := revertAt("3.39", fixtureVolumeID, `{"revert":{"snapshot_id":null}}`)

		assert.Equal(t, http.StatusNotFound, code)
		requireJSON(t, headers)
		assert.Equal(t, "volume 3.39", headers.Get("OpenStack-API-Version"))
		assert.JSONEq(t, fault(http.StatusNotFound, "itemNotFound", "The resource could not be found."), string(body))
		for payload, message := range map[string]string{
			`{"revert":null}`: "Invalid input for field/attribute revert. Value: None. None is not of type 'object'",
			`{"revert":"x"}`:  "Invalid input for field/attribute revert. Value: x. 'x' is not of type 'object'",
			`{"revert":[]}`:   "Invalid input for field/attribute revert. Value: []. [] is not of type 'object'",
			`{"revert":{"snapshot_id":1}}`: "Invalid input for field/attribute snapshot_id. Value: 1. " +
				"1 is not of type 'string', 'null'",
			`{"revert":{"snapshot_id":["a"]}}`: "Invalid input for field/attribute snapshot_id. Value: ['a']. " +
				"['a'] is not of type 'string', 'null'",
			`{"revert":{"snapshot_id":true}}`: "Invalid input for field/attribute snapshot_id. Value: True. " +
				"True is not of type 'string', 'null'",
		} {
			code, headers, body := revert("missing", payload)

			assert.Equal(t, http.StatusBadRequest, code, payload)
			requireJSON(t, headers)
			assert.Equal(t, "volume 3.40", headers.Get("OpenStack-API-Version"), payload)
			assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest", message), string(body), payload)
		}
		code, _, body = revert("missing", `{"revert":{"snapshot_id":null}}`)
		assert.Equal(t, http.StatusNotFound, code)
		assert.JSONEq(t, fault(http.StatusNotFound, "itemNotFound", "Volume missing could not be found."), string(body))
	})

	t.Run("latest snapshot checks", func(t *testing.T) {
		code, _, noSnapshots := revert(fixtureVolumeID, `{"revert":{}}`)
		require.Equal(t, http.StatusBadRequest, code)
		older := create("/snapshots", `{"snapshot":{"volume_id":"`+fixtureVolumeID+`"}}`, "snapshot")
		control(http.MethodPut, "/snapshots/"+older+"/complete-create")
		latest := create("/snapshots", `{"snapshot":{"volume_id":"`+fixtureVolumeID+`"}}`, "snapshot")

		noneCode, _, none := revert(fixtureVolumeID, `{"revert":{"snapshot_id":null,"extra":1}}`)
		olderCode, _, olderBody := revert(fixtureVolumeID, `{"revert":{"snapshot_id":"`+older+`"}}`)
		control(http.MethodPut, "/volumes/"+fixtureVolumeID+"/fault")
		volumeCode, _, volumeBody := revert(fixtureVolumeID, `{"revert":{"snapshot_id":"`+latest+`"}}`)
		control(http.MethodDelete, "/volumes/"+fixtureVolumeID+"/fault")
		snapshotCode, snapshotHeaders, snapshotBody := revert(fixtureVolumeID,
			`{"revert":{"snapshot_id":"`+latest+`"}}`)
		volumeStatus := status("/volumes/"+fixtureVolumeID, "volume")
		snapshotStatus := status("/snapshots/"+latest, "snapshot")

		assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest",
			"Volume "+fixtureVolumeID+" doesn't have any snapshots."), string(noSnapshots))
		assert.Equal(t, http.StatusBadRequest, noneCode)
		assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest",
			"Specified snapshot None is None or not the latest one of volume "+fixtureVolumeID+"."), string(none))
		assert.Equal(t, http.StatusBadRequest, olderCode)
		assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest",
			"Specified snapshot "+older+" is None or not the latest one of volume "+fixtureVolumeID+"."),
			string(olderBody))
		assert.Equal(t, http.StatusConflict, volumeCode)
		assert.JSONEq(t, fault(http.StatusConflict, "conflictingRequest",
			"Invalid volume: Can't revert volume "+fixtureVolumeID+" to its latest snapshot "+latest+
				". Volume's status must be 'available'."), string(volumeBody))
		assert.Equal(t, http.StatusConflict, snapshotCode)
		requireJSON(t, snapshotHeaders)
		assert.JSONEq(t, fault(http.StatusConflict, "conflictingRequest",
			"Invalid snapshot: Can't revert volume "+fixtureVolumeID+" to its latest snapshot "+latest+
				". Snapshot's status must be 'available'."), string(snapshotBody))
		assert.Equal(t, "reverting", volumeStatus)
		assert.Equal(t, "creating", snapshotStatus)
	})

	t.Run("revert and size check", func(t *testing.T) {
		volumeID := create("/volumes", `{"volume":{"size":1,"name":"revertible"}}`, "volume")
		control(http.MethodPut, "/volumes/"+volumeID+"/complete-create")
		snapshotID := create("/snapshots", `{"snapshot":{"volume_id":"`+volumeID+`"}}`, "snapshot")
		control(http.MethodPut, "/snapshots/"+snapshotID+"/complete-create")
		payload := `{"revert":{"snapshot_id":"` + snapshotID + `"}}`

		code, headers, body := revert(volumeID, payload)
		volumeStatus := status("/volumes/"+volumeID, "volume")
		snapshotStatus := status("/snapshots/"+snapshotID, "snapshot")
		extendCode, _, extendBody := request(t, instance, http.MethodPost, collection+"/"+volumeID+"/action",
			`{"os-extend":{"new_size":2}}`, headersAt("3.40"))
		require.Equal(t, http.StatusAccepted, extendCode, "%s", extendBody)
		control(http.MethodPut, "/volumes/"+volumeID+"/complete-extend")
		sizeCode, _, sizeBody := revert(volumeID, payload)

		assert.Equal(t, http.StatusAccepted, code)
		assert.Empty(t, body)
		assert.Equal(t, "volume 3.40", headers.Get("OpenStack-API-Version"))
		assert.Equal(t, "available", volumeStatus)
		assert.Equal(t, "available", snapshotStatus)
		assert.Equal(t, http.StatusBadRequest, sizeCode)
		assert.JSONEq(t, fault(http.StatusBadRequest, "badRequest",
			"Can't revert volume "+volumeID+" to its latest snapshot "+snapshotID+
				". The volume size must be equal to the snapshot size."), string(sizeBody))
	})
}
