package server_test

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_metadata.py#L51-L73
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_metadata.py#L106-L144
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/microversions.py#L70
// https://github.com/Pylons/webob/blob/1.8.11/src/webob/etag.py#L17-L113
func TestVolumeMetadataETagWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	volumes := volumePath + "/" + volumeProjectID(t, provider) + "/volumes"
	collection := volumes + "/" + fixtureVolumeID + "/metadata"
	headers := func(version, ifMatch string) map[string]string {
		values := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
		if ifMatch != "" {
			values["If-Match"] = ifMatch
		}
		return values
	}
	const missingVolumeID = "00000000-0000-0000-0000-000000000000"
	const seed = `{"metadata":{"team/owner":"storage","stage":"draft"}}`
	const document = `{"metadata": {"stage": "draft", "team/owner": "storage"}}`
	sum := md5.Sum([]byte(document))
	etag := hex.EncodeToString(sum[:])
	status, _, body := request(t, instance, http.MethodPut, collection, seed, headers("3.0", ""))
	require.Equal(t, http.StatusOK, status, "%s", body)
	readMetadata := func() map[string]string {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, collection, "", headers("3.0", ""))
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response struct {
			Metadata map[string]string `json:"metadata"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response.Metadata
	}

	status, legacyHeaders, legacyBody := request(t, instance, http.MethodGet, collection, "", headers("3.14", ""))
	status15, etagHeaders, etagBody := request(t, instance, http.MethodGet, collection, "", headers("3.15", ""))

	require.Equal(t, http.StatusOK, status, "%s", legacyBody)
	requireJSON(t, legacyHeaders)
	assert.Empty(t, legacyHeaders.Values("Etag"))
	assert.JSONEq(t, seed, string(legacyBody))
	require.Equal(t, http.StatusOK, status15, "%s", etagBody)
	assert.Equal(t, "text/html; charset=UTF-8", etagHeaders.Get("Content-Type"))
	assert.Equal(t, etag, etagHeaders.Get("Etag"))
	assert.Equal(t, "volume 3.15", etagHeaders.Get("OpenStack-API-Version"))
	assert.NotEmpty(t, etagHeaders.Get("X-Openstack-Request-Id"))
	assert.Equal(t, document, string(etagBody))

	for _, test := range []struct {
		name    string
		method  string
		path    string
		version string
		ifMatch string
		body    string
		status  int
		fault   string
	}{
		{
			name: "stale collection replacement", method: http.MethodPut, path: collection, version: "3.15",
			ifMatch: "stale", body: `{"metadata":{"stage":"stale"}}`, status: http.StatusPreconditionFailed,
		},
		{
			name: "weak collection tag", method: http.MethodPut, path: collection, version: "3.15",
			ifMatch: `W/"` + etag + `"`, body: `{"metadata":{"stage":"weak"}}`, status: http.StatusPreconditionFailed,
		},
		{
			name: "comma joined tags", method: http.MethodPut, path: collection, version: "3.15",
			ifMatch: `"stale","` + etag + `"`, body: `{"metadata":{"stage":"joined"}}`,
			status: http.StatusPreconditionFailed,
		},
		{
			name: "stale item update", method: http.MethodPut, path: collection + "/stage", version: "3.15",
			ifMatch: "stale", body: `{"meta":{"stage":"stale"}}`, status: http.StatusPreconditionFailed,
		},
		{
			name: "stale tag before URI mismatch", method: http.MethodPut, path: collection + "/stage", version: "3.15",
			ifMatch: "stale", body: `{"meta":{"other":"value"}}`, status: http.StatusPreconditionFailed,
		},
		{
			name: "schema before stale tag", method: http.MethodPut, path: collection + "/stage", version: "3.15",
			ifMatch: "stale", body: `{"meta":{"stage":5}}`, status: http.StatusBadRequest,
		},
		{
			name: "URI mismatch after matching tag", method: http.MethodPut, path: collection + "/stage",
			version: "3.15", ifMatch: etag, body: `{"meta":{"other":"value"}}`, status: http.StatusBadRequest,
			fault: "Request body and URI mismatch",
		},
		{
			name: "missing volume with tag", method: http.MethodPut, path: volumes + "/" + missingVolumeID + "/metadata",
			version: "3.15", ifMatch: etag, body: `{"metadata":{"stage":"ready"}}`, status: http.StatusNotFound,
			fault: "Volume 00000000-0000-0000-0000-000000000000 could not be found.",
		},
		{
			name: "missing volume item with tag", method: http.MethodPut,
			path: volumes + "/" + missingVolumeID + "/metadata/stage", version: "3.15", ifMatch: etag,
			body: `{"meta":{"stage":"ready"}}`, status: http.StatusNotFound,
			fault: "Volume " + missingVolumeID + " could not be found.",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, responseHeaders, body := request(t, instance, test.method, test.path, test.body,
				headers(test.version, test.ifMatch))

			assert.Equal(t, test.status, status, "%s", body)
			if test.status == http.StatusPreconditionFailed {
				assert.Empty(t, body)
				assert.Equal(t, "text/html; charset=UTF-8", responseHeaders.Get("Content-Type"))
			}
			if test.fault != "" {
				requireFault(t, body, test.status, map[int]string{
					http.StatusBadRequest: "badRequest", http.StatusNotFound: "itemNotFound",
				}[test.status], test.fault)
			}
			assert.Equal(t, map[string]string{"team/owner": "storage", "stage": "draft"}, readMetadata())
		})
	}

	status, _, body = request(t, instance, http.MethodGet, volumes+"/"+missingVolumeID+"/metadata", "",
		headers("3.15", ""))
	assert.Equal(t, http.StatusNotFound, status)
	requireFault(t, body, http.StatusNotFound, "itemNotFound", "Volume 00000000-0000-0000-0000-000000000000 could not be found.")

	for _, step := range []struct {
		name    string
		method  string
		path    string
		version string
		ifMatch string
		body    string
		want    map[string]string
	}{
		{
			name: "tag ignored below 3.15", method: http.MethodPut, path: collection + "/stage", version: "3.14",
			ifMatch: "stale", body: `{"meta":{"stage":"legacy"}}`,
			want: map[string]string{"team/owner": "storage", "stage": "legacy"},
		},
		{
			name: "create is unconditional", method: http.MethodPost, path: collection, version: "3.15",
			ifMatch: "stale", body: `{"metadata":{"added":"yes"}}`,
			want: map[string]string{"team/owner": "storage", "stage": "legacy", "added": "yes"},
		},
		{
			name: "wildcard tag", method: http.MethodPut, path: collection + "/stage", version: "3.15",
			ifMatch: "*", body: `{"meta":{"stage":"wildcard"}}`,
			want: map[string]string{"team/owner": "storage", "stage": "wildcard", "added": "yes"},
		},
	} {
		status, _, body := request(t, instance, step.method, step.path, step.body, headers(step.version, step.ifMatch))

		require.Equal(t, http.StatusOK, status, "%s: %s", step.name, body)
		assert.Equal(t, step.want, readMetadata(), step.name)
	}

	status, current, body := request(t, instance, http.MethodGet, collection, "", headers("3.15", ""))
	require.Equal(t, http.StatusOK, status, "%s", body)
	fresh := current.Get("Etag")
	require.NotEqual(t, etag, fresh)

	status, _, body = request(t, instance, http.MethodPut, collection+"/stage", `{"meta":{"stage":"quoted"}}`,
		headers("3.15", `W/"stale", "`+fresh+`"`))
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"meta":{"stage":"quoted"}}`, string(body))
	status, _, body = request(t, instance, http.MethodPut, collection, `{"metadata":{"stage":"replaced"}}`,
		headers("3.15", fresh))
	assert.Equal(t, http.StatusPreconditionFailed, status, "%s", body)
	status, current, body = request(t, instance, http.MethodGet, collection, "", headers("3.15", ""))
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut, collection, `{"metadata":{"stage":"replaced"}}`,
		headers("3.15", current.Get("Etag")))

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"metadata":{"stage":"replaced"}}`, string(body))
	assert.Equal(t, map[string]string{"stage": "replaced"}, readMetadata())
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L68-L95
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/utils.py#L571-L580
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/policies/volumes.py#L159-L169
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/microversions.py#L86
func TestVolumeForcedDeleteWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	volumes := volumePath + "/" + volumeProjectID(t, provider) + "/volumes"
	fixture := volumes + "/" + fixtureVolumeID
	missing := volumes + "/00000000-0000-0000-0000-000000000000"
	auth := func(version string) map[string]string {
		return map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + version}
	}

	for _, test := range []struct {
		name    string
		version string
		path    string
		status  int
		kind    string
		message string
	}{
		{
			"force below 3.23", "3.22", missing + "?force=maybe",
			http.StatusNotFound, "itemNotFound", "Volume 00000000-0000-0000-0000-000000000000 could not be found.",
		},
		{
			"cascade below 3.23", "3.0", missing + "?cascade=true&unknown=1",
			http.StatusNotFound, "itemNotFound", "Volume 00000000-0000-0000-0000-000000000000 could not be found.",
		},
		{
			"invalid cascade before force", "3.23", missing + "?force=maybe&cascade=maybe",
			http.StatusBadRequest, "badRequest", "Value 'maybe' for 'cascade' is not a boolean.",
		},
		{
			"force with cascade", "3.23", fixture + "?force=true&cascade=true",
			http.StatusForbidden, "forbidden", "Policy doesn't allow volume:force_delete to be performed.",
		},
		{
			"invalid force", "3.23", fixture + "?force=maybe",
			http.StatusBadRequest, "badRequest", "Value 'maybe' for 'force' is not a boolean.",
		},
		{
			"empty force", "3.23", fixture + "?force=",
			http.StatusBadRequest, "badRequest", "Value '' for 'force' is not a boolean.",
		},
		{
			"invalid force before lookup", "3.23", missing + "?force=maybe",
			http.StatusBadRequest, "badRequest", "Value 'maybe' for 'force' is not a boolean.",
		},
		{
			"last force value wins", "3.23", fixture + "?force=false&force=bogus",
			http.StatusBadRequest, "badRequest", "Value 'bogus' for 'force' is not a boolean.",
		},
		{
			"forced missing volume", "3.23", missing + "?force=true",
			http.StatusNotFound, "itemNotFound", "Volume 00000000-0000-0000-0000-000000000000 could not be found.",
		},
		{
			"forced delete refused", "3.23", fixture + "?force=TRUE",
			http.StatusForbidden, "forbidden", "Policy doesn't allow volume:force_delete to be performed.",
		},
		{
			"forced delete refused at latest", "latest", fixture + "?force=yes",
			http.StatusForbidden, "forbidden", "Policy doesn't allow volume:force_delete to be performed.",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodDelete, test.path, "", auth(test.version))

			require.Equal(t, test.status, status, "%s", body)
			requireJSON(t, headers)
			requireFault(t, body, test.status, test.kind, test.message)
			status, _, body = request(t, instance, http.MethodGet, fixture, "", auth("3.0"))
			assert.Equal(t, http.StatusOK, status, "%s", body)
		})
	}

	for _, query := range []string{"?force=false", "?force=No", "?force=0"} {
		t.Run("unforced "+query, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, volumes,
				`{"volume":{"size":1,"name":"unforced"}}`, auth("3.23"))
			require.Equal(t, http.StatusAccepted, status, "%s", body)
			var created struct {
				Volume struct {
					ID string `json:"id"`
				} `json:"volume"`
			}
			require.NoError(t, json.Unmarshal(body, &created))
			detail := volumes + "/" + created.Volume.ID
			status, _, body = request(t, instance, http.MethodDelete, detail+query, "", auth("3.23"))
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			requireFault(t, body, http.StatusBadRequest, "badRequest",
				"Invalid volume: Volume status must be available or error or error_restoring or "+
					"error_extending or error_managing and must not be migrating, attached, belong to a group, "+
					"have snapshots, awaiting a transfer, or be disassociated from snapshots after volume transfer.")
			status, _, body = request(t, instance, http.MethodPut, volumeCompleteCreatePath(created.Volume.ID), "",
				map[string]string{"X-SandStack-Admin-Token": adminToken})
			require.Equal(t, http.StatusNoContent, status, "%s", body)

			status, _, body = request(t, instance, http.MethodDelete, detail+query, "", auth("3.23"))

			require.Equal(t, http.StatusAccepted, status, "%s", body)
			assert.Empty(t, body)
			status, _, body = request(t, instance, http.MethodGet, detail, "", auth("3.0"))
			assert.Equal(t, http.StatusNotFound, status, "%s", body)
		})
	}
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/volumes.py#L180-L187
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L97-L107
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L475
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L513
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/microversions.py#L66
func TestVolumeGroupFieldByMicroversionWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	volumes := volumePath + "/" + volumeProjectID(t, provider) + "/volumes"

	for _, test := range []struct {
		header   string
		response string
		group    bool
	}{
		{header: "", response: "volume 3.0"},
		{header: "volume 3.12", response: "volume 3.12"},
		{header: "volume 3.13", response: "volume 3.13", group: true},
		{header: "volume latest", response: "volume 3.44", group: true},
	} {
		t.Run(test.response, func(t *testing.T) {
			headers := map[string]string{"X-Auth-Token": provider.Token()}
			if test.header != "" {
				headers["OpenStack-API-Version"] = test.header
			}
			send := func(method, path, body string, status int) map[string]json.RawMessage {
				t.Helper()
				code, responseHeaders, data := request(t, instance, method, path, body, headers)
				require.Equal(t, status, code, "%s", data)
				requireJSON(t, responseHeaders)
				require.Equal(t, test.response, responseHeaders.Get("OpenStack-API-Version"))
				var decoded map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(data, &decoded))
				return decoded
			}
			assertGroup := func(raw json.RawMessage) {
				t.Helper()
				var fields map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(raw, &fields))
				group, ok := fields["group_id"]
				assert.Equal(t, test.group, ok, "%s", raw)
				if ok {
					assert.JSONEq(t, "null", string(group))
				}
			}

			created := send(http.MethodPost, volumes, `{"volume":{"size":1,"name":"grouped"}}`, http.StatusAccepted)
			var volume struct {
				ID string `json:"id"`
			}
			require.NoError(t, json.Unmarshal(created["volume"], &volume))
			shown := send(http.MethodGet, volumes+"/"+volume.ID, "", http.StatusOK)
			updated := send(http.MethodPut, volumes+"/"+volume.ID, `{"volume":{"name":"renamed"}}`, http.StatusOK)
			listed := send(http.MethodGet, volumes+"/detail", "", http.StatusOK)

			assertGroup(created["volume"])
			assertGroup(shown["volume"])
			assertGroup(updated["volume"])
			var items []json.RawMessage
			require.NoError(t, json.Unmarshal(listed["volumes"], &items))
			require.NotEmpty(t, items)
			for _, item := range items {
				assertGroup(item)
			}
		})
	}
}
