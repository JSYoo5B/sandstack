package server_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countedVolumeListOpts struct {
	Name      string `q:"name"`
	Limit     int    `q:"limit"`
	WithCount bool   `q:"with_count"`
}

func (opts countedVolumeListOpts) ToVolumeListQuery() (string, error) {
	query, err := gophercloud.BuildQueryString(opts)
	return query.String(), err
}

type listedCount struct {
	Count *int `json:"count"`
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L154-L213
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/common.py#L297-L332
func TestGophercloudReadsVolumeAndBackupListCounts(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	storage, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	for range 2 {
		_, err := volumes.Create(ctx, storage, volumes.CreateOpts{Size: 1, Name: "counted"}, nil).Extract()
		require.NoError(t, err)
	}
	_, err = backups.Create(ctx, storage, backups.CreateOpts{VolumeID: fixtureVolumeID}).Extract()
	require.NoError(t, err)
	readCounts := func(pager pagination.Pager) ([]*int, []int) {
		t.Helper()
		var counts []*int
		var sizes []int
		require.NoError(t, pager.EachPage(ctx, func(_ context.Context, page pagination.Page) (bool, error) {
			var counted listedCount
			if err := page.(interface{ ExtractInto(any) error }).ExtractInto(&counted); err != nil {
				return false, err
			}
			listed, err := extractListed(page)
			counts, sizes = append(counts, counted.Count), append(sizes, listed)
			return true, err
		}))
		return counts, sizes
	}
	storage.Microversion = "3.44"
	_, legacyErr := volumes.List(storage, countedVolumeListOpts{WithCount: true}).AllPages(ctx)

	storage.Microversion = "3.45"
	volumeCounts, volumePages := readCounts(volumes.List(storage, countedVolumeListOpts{Limit: 2, WithCount: true}))
	filteredCounts, _ := readCounts(volumes.List(storage, countedVolumeListOpts{Name: "counted", WithCount: true}))
	uncounted, _ := readCounts(volumes.List(storage, countedVolumeListOpts{Limit: 2}))
	backupCounts, backupPages := readCounts(backups.ListDetail(storage, backups.ListDetailOpts{WithCount: true}))

	assert.True(t, gophercloud.ResponseCodeIs(legacyErr, http.StatusBadRequest), "%v", legacyErr)
	assert.Equal(t, []int{2, 1}, volumePages)
	require.Len(t, volumeCounts, 2)
	for _, count := range volumeCounts {
		require.NotNil(t, count)
		assert.Equal(t, 3, *count)
	}
	require.Len(t, filteredCounts, 1)
	assert.Equal(t, 2, *filteredCounts[0])
	assert.Equal(t, []*int{nil, nil}, uncounted)
	assert.Equal(t, []int{1}, backupPages)
	require.Len(t, backupCounts, 1)
	assert.Equal(t, 1, *backupCounts[0])
}

func extractListed(page pagination.Page) (int, error) {
	switch page := page.(type) {
	case volumes.VolumePage:
		listed, err := volumes.ExtractVolumes(page)
		return len(listed), err
	case backups.BackupPage:
		listed, err := backups.ExtractBackups(page)
		return len(listed), err
	}
	return 0, nil
}
