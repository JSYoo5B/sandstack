package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (w completedOperationsWire) manageable(kind, query string) []map[string]any {
	w.t.Helper()
	listed := w.asAdmin(http.MethodGet,
		"/manageable_"+kind+"/detail?host=sandstack@sandstack"+query, "", http.StatusOK)
	var entries []map[string]any
	for _, entry := range listed["manageable-"+kind].([]any) {
		entries = append(entries, entry.(map[string]any))
	}
	return entries
}

func manageableNamed(t *testing.T, entries []map[string]any, name string) map[string]any {
	t.Helper()
	for _, entry := range entries {
		if entry["reference"].(map[string]any)["source-name"] == name {
			return entry
		}
	}
	return nil
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/drivers/lvm.py#L663-L774
func TestManageUnmanagedVolumeAndSnapshotWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	volumeID := w.create(`"size":3`)
	snapshotID := w.post("/snapshots",
		`{"snapshot":{"volume_id":"`+volumeID+`"}}`)["snapshot"].(map[string]any)["id"].(string)
	volumeName, snapshotName := "volume-"+volumeID, "_snapshot-"+snapshotID

	held := manageableNamed(t, w.manageable("volumes", ""), volumeName)
	require.NotNil(t, held)
	assert.Equal(t, false, held["safe_to_manage"])
	assert.Equal(t, "already managed", held["reason_not_safe"])
	assert.Equal(t, volumeID, held["cinder_id"])

	w.asAdmin(http.MethodPost, "/snapshots/"+snapshotID+"/action",
		`{"os-unmanage":{}}`, http.StatusAccepted)
	listed := manageableNamed(t, w.manageable("snapshots", ""), snapshotName)
	require.NotNil(t, listed)
	assert.Equal(t, true, listed["safe_to_manage"])
	assert.Nil(t, listed["cinder_id"])
	assert.EqualValues(t, 3, listed["size"])
	assert.Equal(t, map[string]any{"source-name": volumeName}, listed["source_reference"])

	managed := w.asAdmin(http.MethodPost, "/os-snapshot-manage",
		`{"snapshot":{"volume_id":"`+volumeID+`","ref":{"source-name":"`+snapshotName+`"}}}`,
		http.StatusAccepted)["snapshot"].(map[string]any)
	assert.ElementsMatch(t, []string{"id", "created_at", "updated_at", "name", "description", "volume_id",
		"status", "size", "metadata"}, mapKeys(managed))
	snapshot := w.asAdmin(http.MethodGet, "/snapshots/"+managed["id"].(string), "",
		http.StatusOK)["snapshot"].(map[string]any)
	assert.Equal(t, "available", snapshot["status"])
	assert.EqualValues(t, 3, snapshot["size"])
	assert.Nil(t, manageableNamed(t, w.manageable("snapshots", ""), snapshotName))

	w.asAdmin(http.MethodPost, "/snapshots/"+managed["id"].(string)+"/action",
		`{"os-unmanage":{}}`, http.StatusAccepted)
	w.asAdmin(http.MethodPost, "/volumes/"+volumeID+"/action",
		`{"os-unmanage":{}}`, http.StatusAccepted)
	listed = manageableNamed(t, w.manageable("volumes", ""), volumeName)
	require.NotNil(t, listed)
	assert.Equal(t, true, listed["safe_to_manage"])
	assert.Nil(t, listed["reason_not_safe"])

	adopted := w.asAdmin(http.MethodPost, "/os-volume-manage",
		`{"volume":{"host":"sandstack@sandstack","ref":{"source-name":"`+volumeName+`"}}}`,
		http.StatusAccepted)["volume"].(map[string]any)
	id := adopted["id"].(string)
	volume := w.asAdmin(http.MethodGet, "/volumes/"+id, "", http.StatusOK)["volume"].(map[string]any)
	assert.Equal(t, "available", volume["status"])
	assert.EqualValues(t, 3, volume["size"])
	assert.Nil(t, manageableNamed(t, w.manageable("volumes", ""), volumeName))
	assert.NotNil(t, manageableNamed(t, w.manageable("volumes", ""), "volume-"+id))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/volume_utils.py#L869-L926
func TestManageableListPaginationAndResetWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	for _, size := range []string{"2", "4"} {
		id := w.create(`"size":` + size)
		w.asAdmin(http.MethodPost, "/volumes/"+id+"/action",
			`{"os-unmanage":{}}`, http.StatusAccepted)
	}

	ascending := w.manageable("volumes", "&sort=size:asc")
	require.Len(t, ascending, 3)
	marker := url.QueryEscape(`{"source-name":"` +
		ascending[0]["reference"].(map[string]any)["source-name"].(string) + `"}`)
	assert.Equal(t, ascending[1:2], w.manageable("volumes", "&sort=size:asc&limit=1&marker="+marker))
	assert.Equal(t, ascending[2:], w.manageable("volumes", "&sort=size:asc&offset=1&marker="+marker))

	for query, message := range map[string]string{
		"&marker=nope": "marker nope can not be analysed, please use json like format",
		"&marker=" + url.QueryEscape(`{"source-name":"gone"}`): "marker not found: {'source-name': 'gone'}",
	} {
		refused := w.asAdmin(http.MethodGet, "/manageable_volumes?host=sandstack@sandstack"+query, "",
			http.StatusBadRequest)
		assert.Equal(t, "Invalid input received: "+message,
			refused["badRequest"].(map[string]any)["message"])
	}
	summary := w.asAdmin(http.MethodGet, "/os-volume-manage?host=sandstack@sandstack", "", http.StatusOK)
	assert.Len(t, summary["manageable-volumes"].([]any)[0], 3)

	status, _, body := request(t, w.instance, http.MethodPost, "/_sandstack/reset", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	w.admin = issueAdminToken(t, w.instance, "").ID
	assert.Len(t, w.manageable("volumes", ""), 1)
}
