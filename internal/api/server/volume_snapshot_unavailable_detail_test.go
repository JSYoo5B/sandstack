package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudRetriesSnapshotDetailAfterTransientFailure(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	created, err := snapshots.Create(ctx, client, snapshots.CreateOpts{
		VolumeID: fixtureVolumeID, Name: "transient-detail", Metadata: map[string]string{"saved": "value"},
	}).Extract()
	require.NoError(t, err)
	baseline, err := snapshots.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "creating", baseline.Status)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	control := func(action string) {
		t.Helper()
		status, _, body := request(t, instance, http.MethodPut, snapshotControlPath(created.ID, action), "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	control("unavailable-detail")
	control("unavailable-detail")
	control("complete-create")

	for _, detailed := range []bool{false, true} {
		list := snapshots.List(client, snapshots.ListOpts{Status: "available"})
		if detailed {
			list = snapshots.ListDetail(client, snapshots.ListOpts{Status: "available"})
		}
		pages, err := list.AllPages(ctx)
		require.NoError(t, err)
		items, err := snapshots.ExtractSnapshots(pages)
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, created.ID, items[0].ID)
		assert.Equal(t, "available", items[0].Status)
	}
	path := volumePath + "/" + volumeProjectID(t, provider) + "/snapshots/" + created.ID
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, _, body := request(t, instance, http.MethodGet, path+"/metadata", "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, `{"metadata":{"saved":"value"}}`, string(body))
	restored, err := volumes.Create(ctx, client, volumes.CreateOpts{SnapshotID: created.ID}, nil).Extract()
	require.NoError(t, err)
	assert.Equal(t, created.ID, restored.SnapshotID)
	assert.Equal(t, created.Size, restored.Size)
	_, err = volumes.Get(ctx, client, fixtureVolumeID).Extract()
	require.NoError(t, err)

	_, err = snapshots.Get(ctx, client, created.ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)

	recovered, err := snapshots.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, baseline.ID, recovered.ID)
	assert.Equal(t, baseline.Name, recovered.Name)
	assert.Equal(t, baseline.CreatedAt, recovered.CreatedAt)
	assert.Equal(t, baseline.Metadata, recovered.Metadata)
	assert.Equal(t, "available", recovered.Status)
	assert.Equal(t, "100%", recovered.Progress)
	repeated, err := snapshots.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, recovered, repeated)
}

// The transient control is SandStack-specific; Cinder supplies the normal show and fault envelopes.
// https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/v3/snapshots.py
// https://github.com/openstack/cinder/blob/60299d2ecc26cf864bb13a51f10cf3944fd549a0/cinder/api/openstack/wsgi.py#L1200-L1231
func TestCinderSnapshotTransientDetailWireAndControls(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	created, err := snapshots.Create(ctx, client, snapshots.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	control := snapshotControlPath(created.ID, "unavailable-detail")
	detail := volumePath + "/" + volumeProjectID(t, provider) + "/snapshots/" + created.ID
	status, _, baseline := request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", baseline)
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, headers := range []map[string]string{nil, {"X-SandStack-Admin-Token": provider.Token()}} {
			status, _, body := request(t, instance, method, control, "", headers)
			assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
		}
		status, _, body := request(t, instance, method,
			snapshotControlPath(missingNetworkMarker, "unavailable-detail"), "", admin)
		assert.Equal(t, http.StatusNotFound, status, "%s", body)
	}
	status, _, body := request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	assert.Empty(t, body)
	foreignPath := volumePath + "/" + volumeProjectID(t, second) + "/snapshots/" + created.ID
	status, _, body = request(t, instance, http.MethodGet, foreignPath, "",
		map[string]string{"X-Auth-Token": second.Token()})
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
	for _, headers := range []map[string]string{nil, {"X-Auth-Token": "invalid-token"}} {
		status, _, body := request(t, instance, http.MethodGet, detail, "", headers)
		assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	status, _, body = request(t, instance, http.MethodGet, detail, "",
		map[string]string{"X-Auth-Token": unscoped.Token()})
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	status, _, body = request(t, instance, http.MethodGet, detail, "", map[string]string{
		"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.72",
	})
	assert.Equal(t, http.StatusNotAcceptable, status, "%s", body)

	status, headers, body := request(t, instance, http.MethodGet, detail, "", auth)

	requireNovaFault(t, http.StatusServiceUnavailable, "serviceUnavailable", status, headers, body)
	assert.JSONEq(t, `{"serviceUnavailable":{"code":503,"message":"Snapshot details are temporarily unavailable."}}`, string(body))
	assert.Equal(t, "volume 3.0", headers.Get("OpenStack-API-Version"))
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
	assert.Empty(t, headers.Get("Retry-After"))
	status, _, body = request(t, instance, http.MethodGet, detail, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, string(baseline), string(body))
	status, _, body = request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for range 2 {
		status, _, body = request(t, instance, http.MethodDelete, control, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		assert.Empty(t, body)
	}
	_, err = snapshots.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	status, _, body = request(t, instance, http.MethodPut, snapshotControlPath(created.ID, "complete-create"), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPut, control, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	require.NoError(t, snapshots.Delete(ctx, client, created.ID).ExtractErr())
	status, _, body = request(t, instance, http.MethodPut, control, "", admin)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)

	resetSnapshot, err := snapshots.Create(ctx, client, snapshots.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	resetControl := snapshotControlPath(resetSnapshot.ID, "unavailable-detail")
	status, _, body = request(t, instance, http.MethodPut, resetControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	status, _, body = request(t, instance, http.MethodDelete, resetControl, "", admin)
	assert.Equal(t, http.StatusNotFound, status, "%s", body)
}
