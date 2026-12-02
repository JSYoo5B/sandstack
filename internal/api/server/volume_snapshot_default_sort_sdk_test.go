package server_test

import (
	"net/http"
	"slices"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/v3/snapshots.py#L122-L181
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L4025-L4075
func TestGophercloudDefaultsSnapshotSummaryAndDetailPagesToNewest(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	var creationOrder []snapshots.Snapshot
	create := func() {
		t.Helper()
		created, err := snapshots.Create(t.Context(), client, snapshots.CreateOpts{
			VolumeID: fixtureVolumeID, Name: "snapshot default order", Description: "preserved",
			Metadata: map[string]string{"purpose": "default sorting"},
		}).Extract()
		require.NoError(t, err)
		status, _, body := request(t, instance, http.MethodPut,
			snapshotControlPath(created.ID, "complete-create"), "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		current, err := snapshots.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		require.Equal(t, "available", current.Status)
		require.Equal(t, "100%", current.Progress)
		require.Equal(t, volumeProjectID(t, provider), current.ProjectID)
		if len(creationOrder) > 0 {
			require.True(t, creationOrder[len(creationOrder)-1].CreatedAt.Before(current.CreatedAt))
		}
		creationOrder = append(creationOrder, *current)
	}
	for range 6 {
		create()
	}
	ids := func(records []snapshots.Snapshot) []string {
		result := make([]string, len(records))
		for i, record := range records {
			result[i] = record.ID
		}
		return result
	}
	var newest, byID []snapshots.Snapshot
	for {
		newest = slices.Clone(creationOrder)
		slices.Reverse(newest)
		byID = slices.Clone(creationOrder)
		sort.Slice(byID, func(i, j int) bool { return byID[i].ID < byID[j].ID })
		if !slices.Equal(ids(newest), ids(byID)) {
			break
		}
		require.Less(t, len(creationOrder), 12)
		create()
	}
	list := func(t *testing.T, detailed bool, ordering string) []snapshots.Snapshot {
		t.Helper()
		opts := snapshots.ListOpts{Name: "snapshot default order", Status: "available", Limit: 1, Sort: ordering}
		pager := snapshots.List(client, opts)
		if detailed {
			pager = snapshots.ListDetail(client, opts)
		}
		pages, err := pager.AllPages(t.Context())
		require.NoError(t, err)
		found, err := snapshots.ExtractSnapshots(pages)
		require.NoError(t, err)
		return found
	}
	projection := func(records []snapshots.Snapshot, detailed bool) []snapshots.Snapshot {
		result := slices.Clone(records)
		if !detailed {
			// Summary retains the base fields; only detail has these extensions.
			for i := range result {
				result[i].ProjectID, result[i].Progress = "", ""
			}
		}
		return result
	}
	for _, view := range []struct {
		name     string
		detailed bool
	}{{"summary", false}, {"detail", true}} {
		t.Run(view.name, func(t *testing.T) {
			found := list(t, view.detailed, "")
			require.Equal(t, ids(newest), ids(found))
			assert.Equal(t, projection(newest, view.detailed), found)
			assert.Equal(t, projection(newest, view.detailed), list(t, view.detailed, "created_at:desc"))
			assert.Equal(t, projection(byID, view.detailed), list(t, view.detailed, "id:asc"))
		})
	}
	if t.Failed() {
		return
	}
	status, _, body := request(t, instance, http.MethodPut,
		snapshotControlPath(newest[0].ID, "unavailable-detail"), "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection(newest, detailed), list(t, detailed, ""))
	}
	_, err = snapshots.Get(t.Context(), client, newest[0].ID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	for _, expected := range creationOrder {
		current, err := snapshots.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
