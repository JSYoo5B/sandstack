package server_test

import (
	"net/http"
	"slices"
	"sort"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/api/contrib/backups.py#L76-L141
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L6392-L6417
func TestGophercloudDefaultsBackupSummaryAndDetailPagesToNewest(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}
	var creationOrder []backups.Backup
	create := func() {
		t.Helper()
		created, err := backups.Create(t.Context(), client, backups.CreateOpts{
			VolumeID: fixtureVolumeID, Name: "backup default order", Description: "preserved full backup",
		}).Extract()
		require.NoError(t, err)
		status, _, body := request(t, instance, http.MethodPut,
			backupControlPath(created.ID, "complete-create"), "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)
		current, err := backups.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		require.Equal(t, "available", current.Status)
		require.False(t, current.IsIncremental)
		if len(creationOrder) > 0 {
			require.True(t, creationOrder[len(creationOrder)-1].CreatedAt.Before(current.CreatedAt))
		}
		creationOrder = append(creationOrder, *current)
		volume, err := volumes.Get(t.Context(), client, fixtureVolumeID).Extract()
		require.NoError(t, err)
		require.Equal(t, "available", volume.Status)
	}
	for range 6 {
		create()
	}
	ids := func(records []backups.Backup) []string {
		result := make([]string, len(records))
		for i, record := range records {
			result[i] = record.ID
		}
		return result
	}
	var newest, byID []backups.Backup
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
	list := func(t *testing.T, detailed bool, ordering string) []backups.Backup {
		t.Helper()
		pager := backups.List(client, backups.ListOpts{Limit: 1, Sort: ordering})
		if detailed {
			pager = backups.ListDetail(client, backups.ListDetailOpts{Limit: 1, Sort: ordering})
		}
		pages, err := pager.AllPages(t.Context())
		require.NoError(t, err)
		found, err := backups.ExtractBackups(pages)
		require.NoError(t, err)
		return found
	}
	projection := func(records []backups.Backup, detailed bool) []backups.Backup {
		if detailed {
			return records
		}
		result := make([]backups.Backup, len(records))
		for i, record := range records {
			// The SDK summary model retains id/name; wire links have no model field.
			result[i] = backups.Backup{ID: record.ID, Name: record.Name}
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
	source, err := volumes.Get(t.Context(), client, fixtureVolumeID).Extract()
	require.NoError(t, err)
	status, _, body := request(t, instance, http.MethodPut, unavailableVolumeDetailControl, "", admin)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	for _, detailed := range []bool{false, true} {
		assert.Equal(t, projection(newest, detailed), list(t, detailed, ""))
	}
	_, err = volumes.Get(t.Context(), client, fixtureVolumeID).Extract()
	require.True(t, gophercloud.ResponseCodeIs(err, http.StatusServiceUnavailable), "%v", err)
	recovered, err := volumes.Get(t.Context(), client, fixtureVolumeID).Extract()
	require.NoError(t, err)
	assert.Equal(t, source, recovered)
	for _, expected := range creationOrder {
		current, err := backups.Get(t.Context(), client, expected.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &expected, current)
	}
}
