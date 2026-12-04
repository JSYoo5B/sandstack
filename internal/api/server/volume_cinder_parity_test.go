package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type volumeWire struct {
	t        *testing.T
	instance *httptest.Server
	project  string
	auth     map[string]string
}

func newVolumeWire(t *testing.T) volumeWire {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	projectID := volumeProjectID(t, provider)
	return volumeWire{
		t: t, instance: instance, project: projectID,
		auth: map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.0"},
	}
}

func (v volumeWire) path(suffix string) string {
	return volumePath + "/" + v.project + suffix
}

func (v volumeWire) call(method, suffix, body string) (int, []byte) {
	v.t.Helper()
	status, _, data := request(v.t, v.instance, method, v.path(suffix), body, v.auth)
	return status, data
}

func (v volumeWire) createVolume(body string) string {
	v.t.Helper()
	status, data := v.call(http.MethodPost, "/volumes", body)
	require.Equal(v.t, http.StatusAccepted, status, "%s", data)
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(v.t, json.Unmarshal(data, &created))
	return created.Volume.ID
}

func (v volumeWire) createSnapshot(volumeID string) string {
	v.t.Helper()
	status, data := v.call(http.MethodPost, "/snapshots", `{"snapshot":{"volume_id":"`+volumeID+`"}}`)
	require.Equal(v.t, http.StatusAccepted, status, "%s", data)
	var created struct {
		Snapshot struct {
			ID string `json:"id"`
		} `json:"snapshot"`
	}
	require.NoError(v.t, json.Unmarshal(data, &created))
	return created.Snapshot.ID
}

func (v volumeWire) control(path string) {
	v.t.Helper()
	status, _, data := request(v.t, v.instance, http.MethodPut, path, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(v.t, http.StatusNoContent, status, "%s", data)
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L97-L107
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_transfer.py#L33-L67
func TestVolumeRequestsIgnoreUnknownQueryParameters(t *testing.T) {
	wire := newVolumeWire(t)

	showStatus, showBody := wire.call(http.MethodGet, "/volumes/"+fixtureVolumeID+"?unknown=1", "")
	updateStatus, updateBody := wire.call(http.MethodPut, "/volumes/"+fixtureVolumeID+"?unknown=1",
		`{"volume":{"description":"queried"}}`)
	metadataStatus, metadataBody := wire.call(http.MethodGet, "/volumes/"+fixtureVolumeID+"/metadata?x=y", "")
	transferStatus, transferBody := wire.call(http.MethodGet,
		"/os-volume-transfer/00000000-0000-0000-0000-000000000000?unknown=1", "")

	assert.Equal(t, http.StatusOK, showStatus, "%s", showBody)
	assert.Equal(t, http.StatusOK, updateStatus, "%s", updateBody)
	assert.Equal(t, http.StatusOK, metadataStatus, "%s", metadataBody)
	require.Equal(t, http.StatusNotFound, transferStatus, "%s", transferBody)
	requireFault(t, transferBody, http.StatusNotFound, "itemNotFound",
		"Transfer 00000000-0000-0000-0000-000000000000 could not be found.")
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volume_transfer.py#L33-L67
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L6796-L6810
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L120-L138
func TestVolumeTransferListAppliesModelFilters(t *testing.T) {
	wire := newVolumeWire(t)
	status, data := wire.call(http.MethodPost, "/os-volume-transfer",
		`{"transfer":{"volume_id":"`+fixtureVolumeID+`","name":"filtered"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	count := func(query string) int {
		t.Helper()
		status, data := wire.call(http.MethodGet, "/os-volume-transfer"+query, "")
		require.Equal(t, http.StatusOK, status, "%s: %s", query, data)
		var listed struct {
			Transfers []json.RawMessage `json:"transfers"`
		}
		require.NoError(t, json.Unmarshal(data, &listed))
		return len(listed.Transfers)
	}

	byName := count("?name=filtered")
	otherName := count("?name=other")
	byVolume := count("/detail?volume_id=" + fixtureVolumeID)
	unknownColumn := count("?unknown=1")
	allTenants := count("?all_tenants=true")
	invalidLimit, limitBody := wire.call(http.MethodGet, "/os-volume-transfer?limit=x", "")

	assert.Equal(t, 1, byName)
	assert.Zero(t, otherName)
	assert.Equal(t, 1, byVolume)
	assert.Zero(t, unknownColumn)
	assert.Equal(t, 1, allTenants)
	require.Equal(t, http.StatusBadRequest, invalidLimit)
	requireFault(t, limitBody, http.StatusBadRequest, "badRequest", "limit param must be an integer")
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L154-L217
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/volumes.py#L29-L49
func TestVolumeSummaryListWire(t *testing.T) {
	wire := newVolumeWire(t)
	second := wire.createVolume(`{"volume":{"size":1,"name":"second"}}`)

	status, data := wire.call(http.MethodGet, "/volumes?sort=name:asc", "")
	pagedStatus, paged := wire.call(http.MethodGet, "/volumes?sort=name:asc&limit=1", "")
	filteredStatus, filtered := wire.call(http.MethodGet, "/volumes?name=second", "")
	invalidStatus, invalid := wire.call(http.MethodGet, "/volumes?limit=x", "")

	require.Equal(t, http.StatusOK, status, "%s", data)
	var listed struct {
		Volumes []map[string]json.RawMessage `json:"volumes"`
	}
	require.NoError(t, json.Unmarshal(data, &listed))
	require.Len(t, listed.Volumes, 2)
	assert.Len(t, listed.Volumes[0], 3)
	assert.JSONEq(t, `"fixture-volume"`, string(listed.Volumes[0]["name"]))
	assert.JSONEq(t, `"`+second+`"`, string(listed.Volumes[1]["id"]))
	assert.Contains(t, string(listed.Volumes[1]["links"]), "/volume/v3/"+wire.project+"/volumes/"+second)
	require.Equal(t, http.StatusOK, pagedStatus, "%s", paged)
	var page struct {
		Volumes []json.RawMessage `json:"volumes"`
		Links   []struct {
			Href string `json:"href"`
			Rel  string `json:"rel"`
		} `json:"volumes_links"`
	}
	require.NoError(t, json.Unmarshal(paged, &page))
	assert.Len(t, page.Volumes, 1)
	require.Len(t, page.Links, 1)
	assert.Contains(t, page.Links[0].Href, "/volume/v3/"+wire.project+"/volumes?")
	require.Equal(t, http.StatusOK, filteredStatus, "%s", filtered)
	assert.Contains(t, string(filtered), second)
	assert.NotContains(t, string(filtered), fixtureVolumeID)
	require.Equal(t, http.StatusBadRequest, invalidStatus)
	requireFault(t, invalid, http.StatusBadRequest, "badRequest", "limit param must be an integer")
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/contrib/quotas.py#L56-L160
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/quota.py#L851-L922
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/validation/validators.py#L241-L261
func TestVolumeQuotaSetsWire(t *testing.T) {
	wire := newVolumeWire(t)
	snapshotSource := wire.createVolume(`{"volume":{"size":2}}`)
	wire.control(volumeCompleteCreatePath(snapshotSource))
	wire.createSnapshot(snapshotSource)
	quotaPath := "/os-quota-sets/" + wire.project

	showStatus, shown := wire.call(http.MethodGet, quotaPath, "")
	usageStatus, usage := wire.call(http.MethodGet, quotaPath+"?usage=True", "")
	defaultsStatus, defaults := wire.call(http.MethodGet, quotaPath+"/defaults", "")
	otherStatus, other := wire.call(http.MethodGet, "/os-quota-sets/other-project", "")
	badUsageStatus, badUsage := wire.call(http.MethodGet, quotaPath+"?usage=maybe", "")
	updateStatus, update := wire.call(http.MethodPut, quotaPath, `{"quota_set":{"volumes":20}}`)
	badKeyStatus, badKey := wire.call(http.MethodPut, quotaPath, `{"quota_set":{"unknown":1,"cores":2}}`)
	badValueStatus, badValue := wire.call(http.MethodPut, quotaPath, `{"quota_set":{"volumes":-2}}`)
	deleteStatus, deleted := wire.call(http.MethodDelete, quotaPath, "")

	require.Equal(t, http.StatusOK, showStatus, "%s", shown)
	assert.JSONEq(t, `{"quota_set":{"volumes":10,"per_volume_gigabytes":-1,"snapshots":10,"gigabytes":1000,
		"backups":10,"backup_gigabytes":1000,"volumes_standard":-1,"gigabytes_standard":-1,
		"snapshots_standard":-1,"volumes___DEFAULT__":-1,"gigabytes___DEFAULT__":-1,
		"snapshots___DEFAULT__":-1,"groups":10,"id":"`+wire.project+`"}}`, string(shown))
	require.Equal(t, http.StatusOK, usageStatus, "%s", usage)
	var usageSet struct {
		QuotaSet map[string]json.RawMessage `json:"quota_set"`
	}
	require.NoError(t, json.Unmarshal(usage, &usageSet))
	assert.JSONEq(t, `{"limit":10,"in_use":2,"reserved":0}`, string(usageSet.QuotaSet["volumes"]))
	assert.JSONEq(t, `{"limit":1000,"in_use":5,"reserved":0}`, string(usageSet.QuotaSet["gigabytes"]))
	assert.JSONEq(t, `{"limit":-1,"in_use":1,"reserved":0}`, string(usageSet.QuotaSet["snapshots_standard"]))
	assert.JSONEq(t, `"`+wire.project+`"`, string(usageSet.QuotaSet["id"]))
	require.Equal(t, http.StatusOK, defaultsStatus, "%s", defaults)
	assert.Equal(t, string(shown), string(defaults))
	require.Equal(t, http.StatusForbidden, otherStatus)
	requireFault(t, other, http.StatusForbidden, "forbidden",
		"Policy doesn't allow volume_extension:quotas:show to be performed.")
	require.Equal(t, http.StatusBadRequest, badUsageStatus)
	requireFault(t, badUsage, http.StatusBadRequest, "badRequest", "Value 'maybe' for 'usage' is not a boolean.")
	require.Equal(t, http.StatusForbidden, updateStatus)
	requireFault(t, update, http.StatusForbidden, "forbidden",
		"Policy doesn't allow volume_extension:quotas:update to be performed.")
	require.Equal(t, http.StatusBadRequest, badKeyStatus)
	requireFault(t, badKey, http.StatusBadRequest, "badRequest",
		"Invalid input received: Bad key(s) in quota set: unknown, cores")
	require.Equal(t, http.StatusBadRequest, badValueStatus)
	requireFault(t, badValue, http.StatusBadRequest, "badRequest", "volumes must be >= -1")
	require.Equal(t, http.StatusForbidden, deleteStatus)
	requireFault(t, deleted, http.StatusForbidden, "forbidden",
		"Policy doesn't allow volume_extension:quotas:delete to be performed.")
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L478-L513
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/objects/volume.py#L420-L426
func TestVolumeUpdateReplacesMetadata(t *testing.T) {
	wire := newVolumeWire(t)
	status, data := wire.call(http.MethodPut, "/volumes/"+fixtureVolumeID+"/metadata",
		`{"metadata":{"old":"value","keep":"old"}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)

	status, data = wire.call(http.MethodPut, "/volumes/"+fixtureVolumeID,
		`{"volume":{"name":"renamed","metadata":{"keep":"new"}}}`)

	require.Equal(t, http.StatusOK, status, "%s", data)
	var updated struct {
		Volume struct {
			Name     string            `json:"name"`
			Metadata map[string]string `json:"metadata"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(data, &updated))
	assert.Equal(t, "renamed", updated.Volume.Name)
	assert.Equal(t, map[string]string{"keep": "new"}, updated.Volume.Metadata)
	status, data = wire.call(http.MethodGet, "/volumes/"+fixtureVolumeID+"/metadata", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	assert.JSONEq(t, `{"metadata":{"keep":"new"}}`, string(data))
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L360-L480
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/flows/api/create_volume.py#L448-L451
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/utils.py#L178-L207
func TestVolumeCreateWithSeveralSourcesFindsSourcesFirst(t *testing.T) {
	wire := newVolumeWire(t)
	snapshotID := wire.createSnapshot(fixtureVolumeID)
	const missing = "00000000-0000-0000-0000-000000000000"

	bothStatus, both := wire.call(http.MethodPost, "/volumes",
		`{"volume":{"snapshot_id":"`+snapshotID+`","source_volid":"`+fixtureVolumeID+`"}}`)
	missingStatus, missingBody := wire.call(http.MethodPost, "/volumes",
		`{"volume":{"size":1,"snapshot_id":"`+snapshotID+`","source_volid":"`+missing+`"}}`)

	require.Equal(t, http.StatusBadRequest, bothStatus, "%s", both)
	requireFault(t, both, http.StatusBadRequest, "badRequest",
		"Invalid input received: May specify only one of backup, imageRef, snapshot, source volume")
	require.Equal(t, http.StatusNotFound, missingStatus, "%s", missingBody)
	requireFault(t, missingBody, http.StatusNotFound, "itemNotFound", "Volume "+missing+" could not be found.")
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L984-L1010
func TestSnapshotCreateReportsSourceVolumeStatus(t *testing.T) {
	wire := newVolumeWire(t)
	pending := wire.createVolume(`{"volume":{"size":1}}`)

	status, data := wire.call(http.MethodPost, "/snapshots", `{"snapshot":{"volume_id":"`+pending+`"}}`)
	forcedStatus, forced := wire.call(http.MethodPost, "/snapshots",
		`{"snapshot":{"volume_id":"`+pending+`","force":true}}`)

	require.Equal(t, http.StatusBadRequest, status, "%s", data)
	requireFault(t, data, http.StatusBadRequest, "badRequest",
		"Invalid volume: Volume "+pending+" status must be available, but current status is: creating.")
	require.Equal(t, http.StatusBadRequest, forcedStatus, "%s", forced)
	requireFault(t, forced, http.StatusBadRequest, "badRequest",
		"Invalid volume: Volume "+pending+" status must be available, in-use, but current status is: creating.")
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/volumes.py#L68-L95
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/volume/api.py#L476-L536
func TestVolumeCascadeDeleteRemovesSnapshots(t *testing.T) {
	wire := newVolumeWire(t)
	volumeID := wire.createVolume(`{"volume":{"size":1}}`)
	wire.control(volumeCompleteCreatePath(volumeID))
	pendingSnapshot := wire.createSnapshot(volumeID)

	pendingStatus, pendingBody := wire.call(http.MethodDelete, "/volumes/"+volumeID+"?cascade=true", "")
	wire.control(snapshotControlPath(pendingSnapshot, "complete-create"))
	plainStatus, _ := wire.call(http.MethodDelete, "/volumes/"+volumeID, "")
	cascadeStatus, cascadeBody := wire.call(http.MethodDelete, "/volumes/"+volumeID+"?cascade=yes", "")
	snapshotStatus, _ := wire.call(http.MethodGet, "/snapshots/"+pendingSnapshot, "")
	volumeStatus, _ := wire.call(http.MethodGet, "/volumes/"+volumeID, "")

	require.Equal(t, http.StatusBadRequest, pendingStatus, "%s", pendingBody)
	assert.Equal(t, http.StatusBadRequest, plainStatus)
	require.Equal(t, http.StatusAccepted, cascadeStatus, "%s", cascadeBody)
	assert.Equal(t, http.StatusNotFound, snapshotStatus)
	assert.Equal(t, http.StatusNotFound, volumeStatus)
}
