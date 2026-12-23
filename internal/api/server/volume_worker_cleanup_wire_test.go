package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/workers.py#L40-L117
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/manager.py#L577-L635
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L794-L854
func TestWorkerCleanupByAdminWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	projectPath := volumePath + "/" + f.adminProject
	headers := map[string]string{
		"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.24",
	}
	cleaned := func(body string) []string {
		data := f.send(t, http.MethodPost, projectPath+"/workers/cleanup", body, headers, http.StatusAccepted)
		var response map[string][]struct {
			ID      int     `json:"id"`
			Host    string  `json:"host"`
			Binary  string  `json:"binary"`
			Cluster *string `json:"cluster_name"`
		}
		require.NoError(t, json.Unmarshal(data, &response))
		require.Len(t, response, 2)
		assert.Empty(t, response["unavailable"])
		binaries := []string{}
		for _, service := range response["cleaning"] {
			binaries = append(binaries, service.Binary)
		}
		return binaries
	}
	every := []string{"cinder-scheduler", "cinder-volume", "cinder-backup"}

	assert.Empty(t, cleaned(`{}`))
	assert.Empty(t, cleaned(`{"is_up":"no"}`))
	assert.Equal(t, every, cleaned(`{"is_up":true}`))
	assert.Equal(t, every, cleaned(`{"is_up":"Yes","disabled":false}`))
	assert.Empty(t, cleaned(`{"is_up":true,"disabled":true}`))
	assert.Equal(t, []string{"cinder-volume"}, cleaned(`{"is_up":true,"binary":"cinder-volume"}`))
	assert.Empty(t, cleaned(`{"is_up":true,"service_id":1}`))
	assert.Empty(t, cleaned(`{"is_up":true,"cluster_name":"cluster"}`))
	assert.Empty(t, cleaned(`{"is_up":true,"host":"elsewhere"}`))
	assert.Equal(t, every, cleaned(`{"is_up":true,"host":null,"resource_type":"sNAPSHOT",`+
		`"resource_id":"`+fixtureVolumeID+`"}`))

	for _, test := range []struct {
		body, message string
	}{
		{`{"resource_type":"backup"}`,
			"Invalid input received: Resource type Backup not valid, must be Volume or Snapshot"},
		{`{"resource_id":"` + fixtureVolumeID + `"}`,
			"Invalid input received: ('There is no resource with UUID %s pending cleanup.', '" +
				fixtureVolumeID + "')"},
	} {
		data := f.send(t, http.MethodPost, projectPath+"/workers/cleanup", test.body, headers,
			http.StatusBadRequest)

		assert.JSONEq(t, cinderBadRequest(test.message), string(data))
	}
	f.send(t, http.MethodPost, projectPath+"/workers/cleanup", `{"service_id":""}`, headers,
		http.StatusInternalServerError)
}
