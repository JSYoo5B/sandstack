package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L850-L901
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L968-L999
func TestVolumeMethodLookupPrecedesProjectComparisonWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	mismatch := groupFault(t, http.StatusBadRequest, "badRequest", "Malformed request url")
	missing := groupFault(t, http.StatusNotFound, "itemNotFound", "The resource could not be found.")
	unknown := func(action string) string {
		return groupFault(t, http.StatusBadRequest, "badRequest", "There is no such action: "+action+
			". Verify the request body and Content-Type header and try again.")
	}

	for _, test := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{http.MethodPost, "/volumes/id/action", `{"os-extend":{}}`, http.StatusBadRequest, mismatch},
		{http.MethodPost, "/volumes/id/action", `{"revert":{}}`, http.StatusBadRequest, mismatch},
		{http.MethodPost, "/volumes/id/action", `{"os-update_snapshot_status":{}}`, http.StatusBadRequest,
			unknown("os-update_snapshot_status")},
		{http.MethodPost, "/snapshots/id/action", `{"os-extend":{}}`, http.StatusBadRequest, unknown("os-extend")},
		{http.MethodPost, "/backups/id/action", `{"os-unmanage":{}}`, http.StatusBadRequest, unknown("os-unmanage")},
		{http.MethodPost, "/attachments/id/action", `{"os-complete":{}}`, http.StatusBadRequest, mismatch},
		{http.MethodPost, "/groups/action", `{"create-from-src":{}}`, http.StatusBadRequest, mismatch},
		{http.MethodPost, "/groups/id/action", `{"rename":{}}`, http.StatusBadRequest, unknown("rename")},
		{http.MethodPost, "/types/id/action", `{"delete":{}}`, http.StatusBadRequest, mismatch},
		{http.MethodPut, "/group_snapshots/id", `{}`, http.StatusBadRequest, unknown("update")},
		{http.MethodPost, "/consistencygroups/id/action", `{"rename":{}}`, http.StatusNotFound, missing},
		{http.MethodGet, "/workers", "", http.StatusNotFound, missing},
	} {
		t.Run(test.method+" "+test.path+" "+test.body, func(t *testing.T) {
			status, _, body := request(t, f.instance, test.method, volumePath+"/other"+test.path, test.body, f.owner)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, string(body))
		})
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L394-L441
func TestVolumeEmptyImageReferenceFollowsOtherLookupsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	wire := memberGroupWire(t, f)
	group := createdConsistencyGroup(t, wire, `{"consistencygroup":{"volume_types":"standard"}}`)
	invalidImage := groupFault(t, http.StatusBadRequest, "badRequest", invalidImageRefMessage)

	for _, test := range []struct {
		name, body string
		status     int
		want       string
	}{
		{"alone", `{"volume":{"size":1,"imageRef":""}}`, http.StatusBadRequest, invalidImage},
		{"with a group", `{"volume":{"imageRef":"","consistencygroup_id":"` + group + `"}}`,
			http.StatusBadRequest, invalidImage},
		{"with an unknown snapshot", `{"volume":{"imageRef":"","snapshot_id":"` + missingSourceID + `"}}`,
			http.StatusNotFound, groupFault(t, http.StatusNotFound, "itemNotFound",
				"Snapshot "+missingSourceID+" could not be found.")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := wire.call(http.MethodPost, "/volumes", "", test.body)

			assert.Equal(t, test.status, status)
			assert.JSONEq(t, test.want, string(body))
		})
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/schemas/volumes.py#L46-L81
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L443-L455
func TestVolumeBackupSourceBelowItsMicroversionWire(t *testing.T) {
	wire, _, project := newCreateSourcesWire(t)
	source := wire.createdID("3.0", `{"volume":{"size":2}}`)
	wire.control(volumeCompleteCreatePath(source))
	backup := wire.backup(project, source)
	wire.control(backupControlPath(backup, "complete-create"))

	wire.assertFaults([]createSourceFault{
		{"unknown backup", "3.0", `{"volume":{"size":1,"backup_id":"nope"}}`, http.StatusNotFound,
			"Backup nope could not be found."},
		{"number", "3.46", `{"volume":{"size":1,"backup_id":5}}`, http.StatusNotFound,
			"Backup 5 could not be found."},
	})
	for _, empty := range []string{`""`, `null`, `0`, `false`, `[]`, `{}`} {
		status, volume, data := wire.create("3.46", `{"volume":{"size":1,"backup_id":`+empty+`}}`)
		require.Equal(t, http.StatusAccepted, status, "%s: %s", empty, data)
		assert.Equal(t, float64(1), volume["size"], empty)
	}

	status, volume, data := wire.create("3.0", `{"volume":{"backup_id":"`+backup+`"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	assert.Equal(t, float64(2), volume["size"])
	assert.Equal(t, "restoring", wire.read(project + "/backups/" + backup)["status"])
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/transfer/api.py#L165-L174
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L6799-L6813
func TestVolumeTransferFilterOnUnsetColumnWire(t *testing.T) {
	wire := newGroupWire(t)
	status, _, data := wire.call(http.MethodPost, "/volume-transfers", "",
		`{"transfer":{"volume_id":"`+fixtureVolumeID+`"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", data)

	_, _, all := wire.call(http.MethodGet, "/volume-transfers", "", "")
	assert.Contains(t, string(all), fixtureVolumeID)
	for _, column := range []string{"expires_at", "updated_at", "deleted_at"} {
		status, _, body := wire.call(http.MethodGet, "/volume-transfers?"+column+"=2026-01-01", "", "")

		assert.Equal(t, http.StatusOK, status, column)
		assert.JSONEq(t, `{"transfers":[]}`, string(body), column)
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L4547-L4582
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L5007-L5032
func TestVolumeTypesSortByUpdateTimeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	create := func(name string) string {
		var created struct {
			Type struct {
				ID string `json:"id"`
			} `json:"volume_type"`
		}
		require.NoError(t, json.Unmarshal(f.adminRequest(t, http.MethodPost, "/types",
			`{"volume_type":{"name":"`+name+`"}}`, http.StatusOK), &created))
		return created.Type.ID
	}
	older, newer := create("older"), create("newer")
	f.adminRequest(t, http.MethodPut, "/types/"+newer, `{"volume_type":{"description":"first"}}`, http.StatusOK)
	f.adminRequest(t, http.MethodPut, "/types/"+older, `{"volume_type":{"description":"second"}}`, http.StatusOK)

	var listed struct {
		Types []struct {
			Name string `json:"name"`
		} `json:"volume_types"`
	}
	require.NoError(t, json.Unmarshal(
		f.adminRequest(t, http.MethodGet, "/types?sort=updated_at:desc&limit=2", "", http.StatusOK), &listed))

	require.Len(t, listed.Types, 2)
	assert.Equal(t, "older", listed.Types[0].Name)
	assert.Equal(t, "newer", listed.Types[1].Name)
}
