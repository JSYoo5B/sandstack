package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/limits"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var defaultVolumeLimits = limits.Absolute{
	MaxTotalVolumes:         10,
	MaxTotalSnapshots:       10,
	MaxTotalVolumeGigabytes: 1000,
	MaxTotalBackups:         10,
	MaxTotalBackupGigabytes: 1000,
}

// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/v3/limits.py#L27-L49
// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/contrib/used_limits.py#L27-L58
// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/db/api.py#L579-L668
func TestGophercloudLimitsReportProjectUsage(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	primary, err := openstack.NewBlockStorageV3(authenticate(t, instance), endpoint)
	require.NoError(t, err)
	second, err := openstack.NewBlockStorageV3(authenticateSecond(t, instance), endpoint)
	require.NoError(t, err)
	ctx := t.Context()
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	complete := func(path string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, path, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
	}
	absolute := func(client *gophercloud.ServiceClient) limits.Absolute {
		t.Helper()
		got, err := limits.Get(ctx, client).Extract()
		require.NoError(t, err)
		require.NotNil(t, got)
		require.Empty(t, got.Rate)
		return got.Absolute
	}
	before := absolute(second)

	volume, err := volumes.Create(ctx, second, volumes.CreateOpts{Name: "limited", Size: 2}, nil).Extract()
	require.NoError(t, err)
	complete("/_sandstack/volume/volumes/" + volume.ID + "/complete-create")
	snapshot, err := snapshots.Create(ctx, second, snapshots.CreateOpts{VolumeID: volume.ID}).Extract()
	require.NoError(t, err)
	complete(snapshotControlPath(snapshot.ID, "complete-create"))
	backup, err := backups.Create(ctx, second, backups.CreateOpts{VolumeID: volume.ID}).Extract()
	require.NoError(t, err)
	complete(backupControlPath(backup.ID, "complete-create"))
	after := absolute(second)
	primaryAfter := absolute(primary)

	wantAfter := defaultVolumeLimits
	wantAfter.TotalVolumesUsed = 1
	wantAfter.TotalGigabytesUsed = 4
	wantAfter.TotalSnapshotsUsed = 1
	wantAfter.TotalBackupsUsed = 1
	wantAfter.TotalBackupGigabytesUsed = 2
	wantPrimary := defaultVolumeLimits
	wantPrimary.TotalVolumesUsed = 1
	wantPrimary.TotalGigabytesUsed = 1
	assert.Equal(t, defaultVolumeLimits, before)
	assert.Equal(t, wantAfter, after)
	assert.Equal(t, wantPrimary, primaryAfter)
}

// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/views/limits.py#L35-L54
// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/v3/limits.py#L27-L49
// https://github.com/openstack/cinder/blob/134790e4206f4effa503c47965b7d0cc888695a1/cinder/api/microversions.py#L116-L118
func TestCinderLimitsWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	primaryProjectID := volumeProjectID(t, authenticate(t, instance))
	second := authenticateSecond(t, instance)
	headers := map[string]string{"X-Auth-Token": second.Token()}
	path := volumePath + "/" + volumeProjectID(t, second) + "/limits"

	status, responseHeaders, body := request(t, instance, http.MethodGet, path, "", headers)
	foreignStatus, _, foreignBody := request(t, instance, http.MethodGet,
		path+"?project_id="+primaryProjectID, "", headers)

	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, responseHeaders)
	var decoded struct {
		Limits map[string]json.RawMessage `json:"limits"`
	}
	require.NoError(t, json.Unmarshal(body, &decoded))
	assert.Len(t, decoded.Limits, 2)
	assert.JSONEq(t, `[]`, string(decoded.Limits["rate"]))
	assert.JSONEq(t, `{
		"maxTotalVolumes": 10,
		"maxTotalSnapshots": 10,
		"maxTotalVolumeGigabytes": 1000,
		"maxTotalBackups": 10,
		"maxTotalBackupGigabytes": 1000,
		"totalVolumesUsed": 0,
		"totalGigabytesUsed": 0,
		"totalSnapshotsUsed": 0,
		"totalBackupsUsed": 0,
		"totalBackupGigabytesUsed": 0
	}`, string(decoded.Limits["absolute"]))
	assert.Equal(t, http.StatusOK, foreignStatus, "%s", foreignBody)
	assert.JSONEq(t, string(body), string(foreignBody))
}
