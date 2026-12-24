package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/admin_actions.py#L70-L85
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L3038-L3158
func TestVolumeListFiltersByMigrationStatusWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	volumes := volumePath + "/" + f.project + "/volumes"
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(
		f.send(t, http.MethodPost, volumes, `{"volume":{"size":1}}`, f.owner, http.StatusAccepted), &created))
	reset := func(status string) {
		f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/volumes/"+fixtureVolumeID+"/action",
			`{"os-reset_status":{"migration_status":"`+status+`"}}`, f.admin, http.StatusAccepted)
	}
	list := func(version, query string, token map[string]string) []string {
		project := f.project
		if token["X-Auth-Token"] == f.admin["X-Auth-Token"] {
			project = f.adminProject
		}
		path := volumePath + "/" + project + "/volumes?" + query
		var listed struct {
			Volumes []struct {
				ID string `json:"id"`
			} `json:"volumes"`
		}
		require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, path, "", map[string]string{
			"X-Auth-Token": token["X-Auth-Token"], "OpenStack-API-Version": "volume " + version,
		}, http.StatusOK), &listed))
		ids := []string{}
		for _, volume := range listed.Volumes {
			ids = append(ids, volume.ID)
		}
		return ids
	}

	reset("migrating")
	for _, version := range []string{"3.0", "3.31"} {
		assert.Equal(t, []string{fixtureVolumeID}, list(version, "migration_status=migrating", f.owner), version)
		assert.Equal(t, []string{created.Volume.ID}, list(version, "migration_status=None", f.owner), version)
		assert.Empty(t, list(version, "migration_status=error", f.owner), version)
	}
	adminQuery := "all_tenants=1&project_id=" + f.project
	assert.Equal(t, []string{fixtureVolumeID}, list("3.31", adminQuery+"&migration_status=migrating", f.admin))
	assert.Equal(t, []string{fixtureVolumeID}, list("3.34", adminQuery+"&migration_status~=grat", f.admin))

	reset("none")
	assert.Empty(t, list("3.31", "migration_status=migrating", f.owner))
	assert.ElementsMatch(t, []string{fixtureVolumeID, created.Volume.ID}, list("3.31", "migration_status=None", f.owner))
}
