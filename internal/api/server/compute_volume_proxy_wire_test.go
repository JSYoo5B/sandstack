package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type proxiedVolume struct {
	ID          string           `json:"id"`
	Status      string           `json:"status"`
	Size        int              `json:"size"`
	DisplayName *string          `json:"displayName"`
	VolumeType  *string          `json:"volumeType"`
	Attachments []map[string]any `json:"attachments"`
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volumes.py
func TestNovaVolumeProxy(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	call := func(method, path, content string, want int) []byte {
		t.Helper()
		status, _, body := computeCall(t, instance, member, method, path, content)
		require.Equal(t, want, status, "%s %s: %s", method, path, body)
		return body
	}
	list := func(path string) []proxiedVolume {
		t.Helper()
		var listed struct {
			Volumes []proxiedVolume `json:"volumes"`
		}
		require.NoError(t, json.Unmarshal(call(http.MethodGet, path, "", http.StatusOK), &listed))
		return listed.Volumes
	}

	status, headers, body := computeCall(t, instance, member, http.MethodPost, "/os-volumes",
		`{"volume":{"size":"2","display_name":"proxied","metadata":{"a":"b"}}}`)

	require.Equal(t, http.StatusOK, status, "%s", body)
	var created struct {
		Volume proxiedVolume `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	id := created.Volume.ID
	assert.Contains(t, headers.Get("Location"), "/os-volumes/"+id)
	assert.Equal(t, 2, created.Volume.Size)
	assert.Equal(t, "creating", created.Volume.Status)
	require.NotNil(t, created.Volume.DisplayName)
	assert.Equal(t, "proxied", *created.Volume.DisplayName)
	assert.Equal(t, []map[string]any{{}}, created.Volume.Attachments)
	assert.Len(t, list("/os-volumes"), 2)
	assert.Len(t, list("/os-volumes/detail?limit=1"), 1)
	assert.Len(t, list("/os-volumes?offset=1"), 1)
	assert.Empty(t, list("/os-volumes?offset=99999999999999999999"))
	call(http.MethodGet, "/os-volumes/"+id, "", http.StatusOK)

	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Volume absent could not be found."}}`,
		string(call(http.MethodGet, "/os-volumes/absent", "", http.StatusNotFound)))
	call(http.MethodDelete, "/os-volumes/absent", "", http.StatusNotFound)
	assert.Regexp(t, `Invalid input received: .+ \(HTTP 400\) \(Request-ID: req-[0-9a-f-]+\)`,
		string(call(http.MethodDelete, "/os-volumes/"+id, "", http.StatusBadRequest)))
	assert.Contains(t, string(call(http.MethodPost, "/os-volumes", `{"volume":{}}`, http.StatusBadRequest)),
		"'size' is a required property")
	call(http.MethodPost, "/os-volumes", `{"volume":{"size":0}}`, http.StatusBadRequest)
	assert.Contains(t, string(call(http.MethodPost, "/os-volumes",
		`{"volume":{"size":1,"volume_type":"absent"}}`, http.StatusInternalServerError)), "nova.exception.NotFound")
	assert.Contains(t, string(call(http.MethodPost, "/os-volumes",
		`{"volume":{"size":100000}}`, http.StatusForbidden)), "exceed")
	call(http.MethodGet, "/os-volumes?limit=x", "", http.StatusBadRequest)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/snapshots.py
func TestNovaSnapshotProxy(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	call := func(method, path, content string, want int) []byte {
		t.Helper()
		status, _, body := computeCall(t, instance, member, method, path, content)
		require.Equal(t, want, status, "%s %s: %s", method, path, body)
		return body
	}

	body := call(http.MethodPost, "/os-snapshots",
		`{"snapshot":{"volume_id":"`+fixtureVolumeID+`","display_name":"proxied","force":"yes"}}`, http.StatusOK)

	var created struct {
		Snapshot struct {
			ID          string `json:"id"`
			VolumeID    string `json:"volumeId"`
			DisplayName string `json:"displayName"`
		} `json:"snapshot"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	assert.Equal(t, fixtureVolumeID, created.Snapshot.VolumeID)
	assert.Equal(t, "proxied", created.Snapshot.DisplayName)
	item := "/os-snapshots/" + created.Snapshot.ID
	assert.Contains(t, string(call(http.MethodGet, "/os-snapshots", "", http.StatusOK)), created.Snapshot.ID)
	assert.Contains(t, string(call(http.MethodGet, "/os-snapshots/detail", "", http.StatusOK)), created.Snapshot.ID)
	call(http.MethodGet, item, "", http.StatusOK)

	assert.Contains(t, string(call(http.MethodDelete, item, "", http.StatusInternalServerError)),
		"nova.exception.InvalidInput")
	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Snapshot absent could not be found."}}`,
		string(call(http.MethodGet, "/os-snapshots/absent", "", http.StatusNotFound)))
	call(http.MethodDelete, "/os-snapshots/absent", "", http.StatusNotFound)
	assert.Contains(t, string(call(http.MethodPost, "/os-snapshots", `{"snapshot":{"volume_id":"00000000-0000-0000-0000-000000000000"}}`,
		http.StatusInternalServerError)), "nova.exception.VolumeNotFound")
	call(http.MethodPost, "/os-snapshots", `{"snapshot":{"volume_id":"a","force":"maybe"}}`, http.StatusBadRequest)
	call(http.MethodPost, "/os-volumes", `{"volume":{"size":1,"snapshot_id":"absent"}}`, http.StatusNotFound)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/volumes_boot.py
func TestNovaVolumesBootAliasesServers(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)

	status, _, body := computeCall(t, instance, member, http.MethodGet, "/os-volumes_boot/detail", "")

	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), fixtureServerID)
	status, _, body = computeCall(t, instance, member, http.MethodGet, "/os-volumes_boot/"+fixtureServerID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	action := "/os-volumes_boot/" + fixtureServerID + "/action"
	status, _, body = computeCall(t, instance, member, http.MethodPost, action, `{"pause":null}`)
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"There is no such action: pause"}}`, string(body))
	status, _, body = computeCall(t, instance, member, http.MethodPost, action, `{"os-stop":null}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
}

func TestNovaVolumeProxyPolicy(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	reader := computeRoleToken(t, instance, projectID, "reader")

	status, headers, body := computeCall(t, instance, reader, http.MethodPost, "/os-volumes", `{"volume":{"size":1}}`)

	requireNovaPolicyRefusal(t, "os_compute_api:os-volumes:create", status, headers, body)
	status, _, body = computeCall(t, instance, reader, http.MethodGet, "/os-volumes", "")
	assert.Equal(t, http.StatusOK, status, "%s", body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/api_version_request.py
func TestNovaVolumeProxyVersionLimits(t *testing.T) {
	call := hostAdminCall(t)
	tests := []struct {
		method, path, version string
		status                int
	}{
		{http.MethodGet, "/os-volumes", "2.35", http.StatusOK},
		{http.MethodGet, "/os-volumes", "2.36", http.StatusNotFound},
		{http.MethodPost, "/os-volumes", "2.36", http.StatusNotFound},
		{http.MethodGet, "/os-snapshots", "2.36", http.StatusNotFound},
		{http.MethodGet, "/os-volumes_boot", "2.93", http.StatusOK},
	}
	for _, test := range tests {
		status, body := call(test.method, test.path, test.version, "{}")

		assert.Equal(t, test.status, status, "%s %s %s", test.path, test.version, body)
	}
}
