package server_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/admin_actions.py#L162-L183
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/admin_actions.py#L77-L113
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L363-L392
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/volume_actions.py#L231-L241
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1726-L1802
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L417-L519
func TestVolumeMigrationWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owned := volumePath + "/" + f.project + "/volumes/" + fixtureVolumeID
	administered := volumePath + "/" + f.adminProject + "/volumes/" + fixtureVolumeID
	at := func(version string, headers map[string]string) map[string]string {
		return map[string]string{"X-Auth-Token": headers["X-Auth-Token"], "OpenStack-API-Version": "volume " + version}
	}
	migrate := func(version, params string) (int, []byte) {
		status, _, data := request(t, f.instance, http.MethodPost, administered+"/action",
			`{"os-migrate_volume":`+params+`}`, at(version, f.admin))
		return status, data
	}
	volumeStatus := func() string {
		var detail struct {
			Volume struct {
				Status string `json:"status"`
			} `json:"volume"`
		}
		require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, owned, "", f.owner, http.StatusOK), &detail))
		return detail.Volume.Status
	}
	control := func(action string) {
		status, _, data := request(t, f.instance, http.MethodPut,
			"/_sandstack/volume/volumes/"+fixtureVolumeID+"/"+action, "",
			map[string]string{"X-SandStack-Admin-Token": adminToken})
		require.Equal(t, http.StatusNoContent, status, "%s", data)
	}
	conflict := "Invalid volume: Volume " + fixtureVolumeID + " status must be available or in-use, must not be " +
		"migrating, have snapshots, be replicated, be part of a group and destination host/cluster must be " +
		"different than the current one"

	for _, test := range []struct {
		name, version, params string
		status                int
		message               string
	}{
		{"host required before 3.16", "3.15", `{}`, http.StatusBadRequest,
			"Invalid input for field/attribute os-migrate_volume. Value: {}. 'host' is a required property"},
		{"cluster before 3.16", "3.15", `{"host":"a","cluster":"b"}`, http.StatusBadRequest,
			"Invalid input for field/attribute os-migrate_volume. Value: {'host': 'a', 'cluster': 'b'}. " +
				"Additional properties are not allowed ('cluster' was unexpected)"},
		{"empty host before 3.16", "3.15", `{"host":""}`, http.StatusBadRequest,
			"Invalid input received: Host field is missing."},
		{"neither from 3.16", "3.16", `{"host":null}`, http.StatusBadRequest,
			"Invalid input received: One and only one of cluster and host must be set."},
		{"both from 3.16", "3.16", `{"host":"a","cluster":"b"}`, http.StatusBadRequest,
			"Invalid input received: One and only one of cluster and host must be set."},
		{"unknown host", "3.0", `{"host":"elsewhere@lvm#lvm"}`, http.StatusBadRequest,
			"Invalid host: No available service named 'elsewhere@lvm#lvm'"},
		{"unknown cluster", "3.16", `{"cluster":"cluster@backend"}`, http.StatusBadRequest,
			"Invalid host: No available service named 'cluster@backend'"},
		{"same host", "3.0", `{"host":"sandstack@sandstack#sandstack"}`, http.StatusBadRequest, conflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, data := migrate(test.version, test.params)

			kind := map[int]string{http.StatusBadRequest: "badRequest"}[test.status]
			assert.Equal(t, test.status, status)
			assert.JSONEq(t, `{"`+kind+`":{"code":`+strconv.Itoa(test.status)+`,"message":`+
				jsonString(t, test.message)+`}}`, string(data))
			assert.Equal(t, "available", volumeStatus())
		})
	}

	member := f.send(t, http.MethodPost, owned+"/action", `{"os-migrate_volume":{"host":"sandstack@sandstack"}}`,
		f.owner, http.StatusForbidden)
	missing := f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/volumes/"+missingSourceID+"/action",
		`{"os-migrate_volume":{"host":"sandstack@sandstack"}}`, f.admin, http.StatusNotFound)
	assertCinderPolicyRefusal(t, member, "volume_extension:volume_admin_actions:migrate_volume")
	assert.Contains(t, string(missing), "Volume "+missingSourceID+" could not be found.")

	status, data := migrate("3.0", `{"host":"sandstack@sandstack","lock_volume":"yes"}`)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	locked := volumeStatus()
	again, againData := migrate("3.0", `{"host":"sandstack@sandstack#other"}`)
	deleted := f.send(t, http.MethodDelete, owned, "", f.owner, http.StatusBadRequest)
	control("complete-migrate")
	completed := volumeStatus()
	status, data = migrate("3.16", `{"host":"sandstack@sandstack#other","lock_volume":false}`)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	unlocked := volumeStatus()
	control("fail-migrate")

	assert.Empty(t, data)
	assert.Equal(t, "maintenance", locked)
	assert.Equal(t, http.StatusBadRequest, again)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":`+jsonString(t, conflict)+`}}`, string(againData))
	assert.Contains(t, string(deleted), "must not be migrating")
	assert.Equal(t, "available", completed)
	assert.Equal(t, "available", unlocked)
	assert.Equal(t, "available", volumeStatus())
}
