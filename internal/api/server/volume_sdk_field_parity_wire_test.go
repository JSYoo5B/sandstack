package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/schemas/scheduler_hints.py#L23-L78
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L360-L378
func TestVolumeSchedulerHintsFollowCinderSchemaWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	path := volumePath + "/" + f.project + "/volumes"
	const invalid = "Invalid input for field/attribute "
	for _, step := range []struct{ hints, message string }{
		{`{"same_host":"web"}`, invalid + "same_host. Value: web. 'web' is not valid under any of the given schemas"},
		{`{"different_host":["web"]}`,
			invalid + "different_host. Value: ['web']. ['web'] is not valid under any of the given schemas"},
		{`{"same_host":["` + fixtureVolumeID + `","` + fixtureVolumeID + `"]}`,
			invalid + "same_host. Value: ['" + fixtureVolumeID + "', '" + fixtureVolumeID + "']. ['" +
				fixtureVolumeID + "', '" + fixtureVolumeID + "'] is not valid under any of the given schemas"},
		{`{"local_to_instance":5}`,
			invalid + "local_to_instance. Value: 5. 5 is not valid under any of the given schemas"},
		{`{"query":["="]}`, invalid + "query. Value: ['=']. ['='] is not of type 'string', 'object'"},
	} {
		body := f.send(t, http.MethodPost, path,
			`{"volume":{"size":1},"OS-SCH-HNT:scheduler_hints":`+step.hints+`}`, f.owner, http.StatusBadRequest)

		assert.JSONEq(t, cinderBadRequest(step.message), string(body), step.hints)
	}

	for _, hints := range []string{
		"null", `{"same_host":"` + fixtureVolumeID + `","query":{},"local_to_instance":null,"other":5}`,
	} {
		f.send(t, http.MethodPost, path,
			`{"volume":{"size":1},"OS-SCH-HNT:scheduler_hints":`+hints+`}`, f.owner, http.StatusAccepted)
	}
	hinted, err := volumes.Create(t.Context(), ownerVolumeClient(t, f), volumes.CreateOpts{Size: 1},
		volumes.SchedulerHintOpts{
			DifferentHost: []string{fixtureVolumeID}, SameHost: []string{fixtureVolumeID},
			LocalToInstance: fixtureServerID, Query: `[">=","$free_capacity_gb","1"]`,
			AdditionalProperties: map[string]any{"group": "blue"},
		}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "creating", hinted.Status)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L482-L515
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/objects/volume.py#L395-L442
func TestVolumeUpdateReportsThePreviousUpdateTimeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	path := volumePath + "/" + f.project + "/volumes/" + fixtureVolumeID
	updateTime := func(data []byte) string {
		t.Helper()
		var response struct {
			Volume struct {
				Name      string  `json:"name"`
				UpdatedAt *string `json:"updated_at"`
			} `json:"volume"`
		}
		require.NoError(t, json.Unmarshal(data, &response))
		require.NotNil(t, response.Volume.UpdatedAt)
		return response.Volume.Name + " " + *response.Volume.UpdatedAt
	}
	before := updateTime(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK))

	renamed := updateTime(f.send(t, http.MethodPut, path, `{"volume":{"name":"fixture-volume","description":"new"}}`,
		f.owner, http.StatusOK))
	after := updateTime(f.send(t, http.MethodGet, path, "", f.owner, http.StatusOK))
	tagged := updateTime(f.send(t, http.MethodPut, path, `{"volume":{"metadata":{"tier":"gold"}}}`,
		f.owner, http.StatusOK))

	assert.Equal(t, before, renamed)
	assert.NotEqual(t, before, after)
	assert.Equal(t, after, tagged)
}
