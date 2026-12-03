package server_test

import (
	"encoding/json"
	"mime"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_metadata.py#L106-L173
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/volume_metadata.py#L25-L49
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L150-L158
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L335-L350
func TestVolumeMetadataItemWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	volumes := volumePath + "/" + volumeProjectID(t, provider) + "/volumes"
	collection := volumes + "/" + fixtureVolumeID + "/metadata"
	auth := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.0"}
	const seed = `{"metadata":{"team/owner":"storage","stage":"draft"}}`
	status, _, body := request(t, instance, http.MethodPut, collection, seed, auth)
	require.Equal(t, http.StatusOK, status, "%s", body)

	status, headers, body := request(t, instance, http.MethodGet, collection+"/stage", "", auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
	assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
	assert.JSONEq(t, `{"meta":{"stage":"draft"}}`, string(body))

	status, _, body = request(t, instance, http.MethodGet, collection+"/absent", "", auth)
	assert.Equal(t, http.StatusNotFound, status)
	requireFault(t, body, http.StatusNotFound, "itemNotFound",
		"Volume "+fixtureVolumeID+" has no metadata with key absent.")
	const missing = "00000000-0000-0000-0000-000000000000"
	status, _, body = request(t, instance, http.MethodGet, volumes+"/"+missing+"/metadata/stage", "", auth)
	assert.Equal(t, http.StatusNotFound, status)
	requireFault(t, body, http.StatusNotFound, "itemNotFound", "Volume "+missing+" could not be found.")

	status, _, body = request(t, instance, http.MethodPut, collection+"/stage", `{"meta":{"other":"value"}}`, auth)
	assert.Equal(t, http.StatusBadRequest, status)
	requireFault(t, body, http.StatusBadRequest, "badRequest", "Request body and URI mismatch")
	for _, invalid := range []string{
		`{}`,
		`{"meta":null}`,
		`{"meta":{}}`,
		`{"meta":{"stage":"ready","other":"value"}}`,
		`{"meta":{"stage":null}}`,
		`{"meta":{"stage":5}}`,
		`{"meta":{"stage":"ready","stage":"duplicate"}}`,
		`{"meta":{"stage":"` + strings.Repeat("v", 256) + `"}}`,
		`{"meta":{"stage":"ready"},"extra":true}`,
		`{"metadata":{"stage":"ready"}}`,
	} {
		status, headers, body := request(t, instance, http.MethodPut, collection+"/stage", invalid, auth)
		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", invalid, body)
		requireJSON(t, headers)
		var fault map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &fault))
		assert.Contains(t, fault, "badRequest")
	}
	longKey := strings.Repeat("k", 256)
	status, _, body = request(t, instance, http.MethodPut, collection+"/"+longKey,
		`{"meta":{"`+longKey+`":"value"}}`, auth)
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut, volumes+"/"+missing+"/metadata/stage",
		`{"meta":{"stage":"ready"}}`, auth)
	assert.Equal(t, http.StatusNotFound, status)
	requireFault(t, body, http.StatusNotFound, "itemNotFound", "Volume "+missing+" could not be found.")
	status, _, _ = request(t, instance, http.MethodPut, collection+"/stage", `{"meta":{"stage":"ready"}}`, nil)
	assert.Equal(t, http.StatusUnauthorized, status)
	status, _, _ = request(t, instance, http.MethodGet, collection+"/stage?verbose=1", "", auth)
	assert.Equal(t, http.StatusBadRequest, status)
	status, headers, body = request(t, instance, http.MethodGet, collection+"/team%2Fowner", "", auth)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	mediaType, _, _ := mime.ParseMediaType(headers.Get("Content-Type"))
	assert.NotEqual(t, "application/json", mediaType)

	status, headers, body = request(t, instance, http.MethodPut, collection+"/stage", `{"meta":{"stage":"ready"}}`, auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"meta":{"stage":"ready"}}`, string(body))

	status, headers, body = request(t, instance, http.MethodDelete, collection+"/stage", "", auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Empty(t, body)
	assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))

	status, _, body = request(t, instance, http.MethodDelete, collection+"/stage", "", auth)
	assert.Equal(t, http.StatusNotFound, status)
	requireFault(t, body, http.StatusNotFound, "itemNotFound",
		"Volume "+fixtureVolumeID+" has no metadata with key stage.")
	status, _, body = request(t, instance, http.MethodDelete, volumes+"/"+missing+"/metadata/stage", "", auth)
	assert.Equal(t, http.StatusNotFound, status)
	requireFault(t, body, http.StatusNotFound, "itemNotFound", "Volume "+missing+" could not be found.")
	status, _, body = request(t, instance, http.MethodGet, collection, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"metadata":{"team/owner":"storage"}}`, string(body))
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/snapshot_metadata.py#L61-L136
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/schemas/snapshot_metadata.py#L15-L51
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L361-L363
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L433-L434
func TestSnapshotMetadataItemWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	snapshots := volumePath + "/" + volumeProjectID(t, provider) + "/snapshots"
	auth := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.0"}
	status, _, body := request(t, instance, http.MethodPost, snapshots,
		`{"snapshot":{"volume_id":"`+fixtureVolumeID+`","metadata":{"source/key":"kept","stage":"draft"}}}`, auth)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Snapshot struct {
			ID string `json:"id"`
		} `json:"snapshot"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	snapshotID := created.Snapshot.ID
	status, _, body = request(t, instance, http.MethodPut, snapshotControlPath(snapshotID, "complete-create"), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	collection := snapshots + "/" + snapshotID + "/metadata"

	status, headers, body := request(t, instance, http.MethodGet, collection+"/stage", "", auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"meta":{"stage":"draft"}}`, string(body))

	status, _, body = request(t, instance, http.MethodGet, collection+"/absent", "", auth)
	assert.Equal(t, http.StatusNotFound, status)
	requireFault(t, body, http.StatusNotFound, "itemNotFound",
		"Snapshot "+snapshotID+" has no metadata with key absent.")
	const missing = "00000000-0000-0000-0000-000000000000"
	status, _, body = request(t, instance, http.MethodGet, snapshots+"/"+missing+"/metadata/stage", "", auth)
	assert.Equal(t, http.StatusNotFound, status)
	requireFault(t, body, http.StatusNotFound, "itemNotFound", "Snapshot "+missing+" could not be found.")
	status, _, body = request(t, instance, http.MethodPut, collection+"/stage", `{"meta":{"other":"value"}}`, auth)
	assert.Equal(t, http.StatusBadRequest, status)
	requireFault(t, body, http.StatusBadRequest, "badRequest", "Request body and URI mismatch")
	for _, invalid := range []struct{ key, body string }{
		{"stage", `{"meta":{}}`},
		{"stage", `{"meta":{"stage":"ready","other":"value"}}`},
		{"stage", `{"meta":{"stage":null}}`},
		{"stage", `{"meta":{"stage":"` + strings.Repeat("v", 256) + `"}}`},
		{"a+b", `{"meta":{"a+b":"value"}}`},
		{"stage", `{"metadata":{"stage":"ready"}}`},
	} {
		status, _, body := request(t, instance, http.MethodPut, collection+"/"+invalid.key, invalid.body, auth)
		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", invalid.body, body)
	}

	status, headers, body = request(t, instance, http.MethodPut, collection+"/stage",
		`{"meta":{"stage":"ready"},"extra":true}`, auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"meta":{"stage":"ready"}}`, string(body))

	status, _, body = request(t, instance, http.MethodDelete, collection+"/stage", "", auth)

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Empty(t, body)

	status, _, body = request(t, instance, http.MethodDelete, collection+"/stage", "", auth)
	assert.Equal(t, http.StatusNotFound, status)
	requireFault(t, body, http.StatusNotFound, "itemNotFound",
		"Snapshot "+snapshotID+" has no metadata with key stage.")
	status, _, body = request(t, instance, http.MethodGet, collection, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"metadata":{"source/key":"kept"}}`, string(body))
}
