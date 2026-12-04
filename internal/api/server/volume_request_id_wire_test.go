package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAcceptedCinderV3ResponsesCarryDistinctRequestIDs(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	project := volumePath + "/" + volumeProjectID(t, provider)
	collection := project + "/volumes"
	detail := collection + "/" + fixtureVolumeID
	auth := map[string]string{
		"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.0",
		"Content-Type": "application/json",
	}
	seen := make(map[string]bool)
	probe := func(method, path, body string, want int) []byte {
		t.Helper()
		status, headers, data := request(t, instance, method, path, body, auth)
		require.Equal(t, want, status, "%s", data)
		values := headers.Values("X-Openstack-Request-Id")
		require.Len(t, values, 1)
		id := values[0]
		require.Regexp(t,
			`^req-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, id)
		assert.False(t, seen[id], "each response has a fresh request ID")
		seen[id] = true
		if method == http.MethodDelete {
			assert.Empty(t, headers.Values("X-Compute-Request-Id"))
		} else {
			assert.Equal(t, []string{id}, headers.Values("X-Compute-Request-Id"))
		}
		assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
		return data
	}

	baseline := probe(http.MethodGet, detail, "", http.StatusOK)
	for _, path := range []string{
		collection + "/detail", detail + "/metadata", project + "/types",
		project + "/limits", project + "/os-availability-zone",
		project + "/snapshots", project + "/backups", project + "/os-volume-transfer",
	} {
		probe(http.MethodGet, path, "", http.StatusOK)
	}
	probe(http.MethodGet, collection+"/"+missingNetworkMarker, "", http.StatusNotFound)
	probe(http.MethodGet, detail+"?unsupported=x", "", http.StatusBadRequest)
	probe(http.MethodPost, detail+"/action", `{"unsupported":{}}`, http.StatusBadRequest)

	createdBody := probe(http.MethodPost, collection,
		`{"volume":{"size":1,"name":"request tracing"}}`, http.StatusAccepted)
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(createdBody, &created))
	require.NotEmpty(t, created.Volume.ID)
	createdPath := collection + "/" + created.Volume.ID
	probe(http.MethodGet, createdPath, "", http.StatusOK)
	probe(http.MethodPut, createdPath, `{"volume":{"name":"traced rename"}}`, http.StatusOK)
	status, _, body := request(t, instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+created.Volume.ID+"/complete-create", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	probe(http.MethodDelete, createdPath, "", http.StatusAccepted)
	probe(http.MethodGet, createdPath, "", http.StatusNotFound)

	status, _, body = request(t, instance, http.MethodPut, unavailableVolumeDetailControl, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	probe(http.MethodGet, detail, "", http.StatusServiceUnavailable)
	recovered := probe(http.MethodGet, detail, "", http.StatusOK)
	assert.JSONEq(t, string(baseline), string(recovered))
}
