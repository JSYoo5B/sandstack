package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type cinderWire struct {
	t        *testing.T
	instance *httptest.Server
	project  string
	auth     map[string]string
}

func newCinderWire(t *testing.T) cinderWire {
	t.Helper()
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	return cinderWire{
		t: t, instance: instance,
		project: volumePath + "/" + volumeProjectID(t, provider),
		auth:    map[string]string{"X-Auth-Token": provider.Token(), "Content-Type": "application/json"},
	}
}

func (c cinderWire) send(method, path, body string) (int, http.Header, []byte) {
	c.t.Helper()
	return request(c.t, c.instance, method, c.project+path, body, c.auth)
}

func (c cinderWire) createAvailableVolume() string {
	c.t.Helper()
	status, _, body := c.send(http.MethodPost, "/volumes", `{"volume":{"size":1,"name":"cinder-responses"}}`)
	require.Equal(c.t, http.StatusAccepted, status, "%s", body)
	var created struct {
		Volume map[string]any `json:"volume"`
	}
	require.NoError(c.t, json.Unmarshal(body, &created))
	id, _ := created.Volume["id"].(string)
	require.NotEmpty(c.t, id)
	status, _, body = request(c.t, c.instance, http.MethodPut, volumeCompleteCreatePath(id), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(c.t, http.StatusNoContent, status, "%s", body)
	return id
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/volume_tenant_attribute.py#L20-L37
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/flows/api/create_volume.py#L548-L555
func TestCinderVolumeTenantAttributeOnlyInDetailViewsWire(t *testing.T) {
	wire := newCinderWire(t)

	status, _, created := wire.send(http.MethodPost, "/volumes", `{"volume":{"size":1}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", created)
	var createdBody map[string]map[string]any
	require.NoError(t, json.Unmarshal(created, &createdBody))
	id, _ := createdBody["volume"]["id"].(string)
	status, _, updated := wire.send(http.MethodPut, "/volumes/"+id, `{"volume":{"name":"renamed"}}`)
	require.Equal(t, http.StatusOK, status, "%s", updated)
	var updatedBody map[string]map[string]any
	require.NoError(t, json.Unmarshal(updated, &updatedBody))
	status, _, shown := wire.send(http.MethodGet, "/volumes/"+id, "")
	require.Equal(t, http.StatusOK, status, "%s", shown)
	var shownBody map[string]map[string]any
	require.NoError(t, json.Unmarshal(shown, &shownBody))

	for name, volume := range map[string]map[string]any{
		"create": createdBody["volume"], "update": updatedBody["volume"], "show": shownBody["volume"],
	} {
		assert.Contains(t, volume, "replication_status", name)
		assert.Nil(t, volume["replication_status"], name)
	}
	assert.NotContains(t, createdBody["volume"], "os-vol-tenant-attr:tenant_id")
	assert.NotContains(t, updatedBody["volume"], "os-vol-tenant-attr:tenant_id")
	assert.Equal(t, wire.project[len(volumePath)+1:], shownBody["volume"]["os-vol-tenant-attr:tenant_id"])
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L525-L549
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L68-L95
func TestCinderEmptyResponsesFollowTheirControllerWire(t *testing.T) {
	wire := newCinderWire(t)
	volumeID := wire.createAvailableVolume()
	status, _, body := wire.send(http.MethodPost, "/volumes/"+volumeID+"/metadata", `{"metadata":{"k":"v"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = wire.send(http.MethodPost, "/snapshots", `{"snapshot":{"volume_id":"`+volumeID+`"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	var snapshot struct {
		Snapshot struct {
			ID string `json:"id"`
		} `json:"snapshot"`
	}
	require.NoError(t, json.Unmarshal(body, &snapshot))
	status, _, body = request(t, wire.instance, http.MethodPut, snapshotControlPath(snapshot.Snapshot.ID, "complete-create"),
		"", map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	for _, step := range []struct {
		name, method, path, body string
		status                   int
		contentType              string
		computeID                bool
	}{
		{"extend", http.MethodPost, "/volumes/" + volumeID + "/action", `{"os-extend":{"new_size":2}}`,
			http.StatusAccepted, "application/json", true},
		{"bootable", http.MethodPost, "/volumes/" + volumeID + "/action", `{"os-set_bootable":{"bootable":true}}`,
			http.StatusOK, "application/json", true},
		{"metadata item delete", http.MethodDelete, "/volumes/" + volumeID + "/metadata/k", "",
			http.StatusOK, "text/html; charset=UTF-8", false},
		{"snapshot delete", http.MethodDelete, "/snapshots/" + snapshot.Snapshot.ID, "",
			http.StatusAccepted, "text/html; charset=UTF-8", false},
	} {
		status, headers, body := wire.send(step.method, step.path, step.body)

		assert.Equal(t, step.status, status, "%s: %s", step.name, body)
		assert.Empty(t, body, step.name)
		assert.Equal(t, step.contentType, headers.Get("Content-Type"), step.name)
		assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"), step.name)
		if step.computeID {
			assert.Equal(t, headers.Get("X-Openstack-Request-Id"), headers.Get("X-Compute-Request-Id"), step.name)
		} else {
			assert.Empty(t, headers.Values("X-Compute-Request-Id"), step.name)
		}
	}
	request(t, wire.instance, http.MethodPut, "/_sandstack/volume/volumes/"+volumeID+"/complete-extend", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})

	status, headers, body := wire.send(http.MethodDelete, "/volumes/"+volumeID, "")

	assert.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	assert.Equal(t, "text/html; charset=UTF-8", headers.Get("Content-Type"))
	assert.NotEmpty(t, headers.Get("X-Openstack-Request-Id"))
	assert.Empty(t, headers.Values("X-Compute-Request-Id"))
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L335-L336
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L1576-L1600
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/parameter_types.py#L220-L227
func TestCinderVolumeFaultMessagesWire(t *testing.T) {
	wire := newCinderWire(t)
	volumeID := wire.createAvailableVolume()
	const absent = "8d3c9f4e-2b1a-4c5d-9e6f-7a8b9c0d1e2f"
	status, _, body := wire.send(http.MethodPost, "/snapshots", `{"snapshot":{"volume_id":"`+volumeID+`"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, _, body = wire.send(http.MethodPost, "/volumes/"+volumeID+"/action", `{"os-reserve":{}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)

	for _, step := range []struct {
		name, method, path, body string
		status                   int
		kind, message            string
	}{
		{"missing volume", http.MethodGet, "/volumes/" + absent, "",
			http.StatusNotFound, "itemNotFound", "Volume " + absent + " could not be found."},
		{"missing snapshot", http.MethodGet, "/snapshots/" + absent, "",
			http.StatusNotFound, "itemNotFound", "Snapshot " + absent + " could not be found."},
		{"missing type by name", http.MethodPost, "/volumes", `{"volume":{"size":1,"volume_type":"absent"}}`,
			http.StatusNotFound, "itemNotFound", "Volume type with name absent could not be found."},
		{"missing type by ID", http.MethodGet, "/types/" + absent, "",
			http.StatusNotFound, "itemNotFound", "Volume type " + absent + " could not be found."},
		{"missing source snapshot", http.MethodPost, "/volumes", `{"volume":{"snapshot_id":"` + absent + `"}}`,
			http.StatusNotFound, "itemNotFound", "Snapshot " + absent + " could not be found."},
		{"zero size", http.MethodPost, "/volumes", `{"volume":{"size":0}}`, http.StatusBadRequest, "badRequest",
			"Invalid input for field/attribute size. Value: 0. 0 is less than the minimum of 1"},
		{"text size", http.MethodPost, "/volumes", `{"volume":{"size":"large"}}`, http.StatusBadRequest, "badRequest",
			"Invalid input for field/attribute size. Value: large. 'large' does not match '^[0-9]+$'"},
		{"text new size", http.MethodPost, "/volumes/" + volumeID + "/action", `{"os-extend":{"new_size":"large"}}`,
			http.StatusBadRequest, "badRequest",
			"Invalid input for field/attribute new_size. Value: large. 'large' does not match '^[0-9]+$'"},
		{"same size", http.MethodPost, "/volumes/" + volumeID + "/action", `{"os-extend":{"new_size":"1"}}`,
			http.StatusBadRequest, "badRequest",
			"Invalid input received: New size for extend must be greater than current size. (current: 1, extended: 1)."},
		{"extend reserved", http.MethodPost, "/volumes/" + volumeID + "/action", `{"os-extend":{"new_size":2}}`,
			http.StatusBadRequest, "badRequest",
			"Invalid volume: Volume " + volumeID + " status must be '{'status': 'available'}' to extend, currently attaching."},
		{"unknown action", http.MethodPost, "/volumes/" + volumeID + "/action", `{"os-unknown":null}`,
			http.StatusBadRequest, "badRequest",
			"There is no such action: os-unknown. Verify the request body and Content-Type header and try again."},
		{"delete with snapshot", http.MethodDelete, "/volumes/" + volumeID, "", http.StatusBadRequest, "badRequest",
			"Invalid volume: Volume status must be available or error or error_restoring or error_extending or " +
				"error_managing and must not be migrating, attached, belong to a group, have snapshots, awaiting a " +
				"transfer, or be disassociated from snapshots after volume transfer."},
	} {
		status, headers, body := wire.send(step.method, step.path, step.body)

		assert.Equal(t, step.status, status, "%s: %s", step.name, body)
		requireJSON(t, headers)
		requireFault(t, body, step.status, step.kind, step.message)
	}
}
