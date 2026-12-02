package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// Cinder appends ID using the first requested direction, giving creation-time
// ties descending ID order and using the same tuple for marker comparisons.
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/common/sqlalchemyutils.py#L132-L179
func TestNewestVolumePagesUseCreationTimeAndDescendingIDTies(t *testing.T) {
	initial := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	current := initial.Add(time.Hour)
	seed := domain.Volume{
		ID: "ffffffff-0000-4000-8000-000000000000", ProjectID: "owner",
		CreatedAt: initial, State: domain.StateAvailable,
	}
	ids := []string{
		"90000000-0000-4000-8000-000000000000",
		"10000000-0000-4000-8000-000000000000",
		"30000000-0000-4000-8000-000000000000",
	}
	service := app.New(seed, func() time.Time { return current }, func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	older, err := service.Create(seed.ProjectID, "user", "selected", "", 1)
	require.NoError(t, err)
	current = current.Add(time.Hour)
	newLow, err := service.Create(seed.ProjectID, "user", "selected", "", 1)
	require.NoError(t, err)
	newHigh, err := service.Create(seed.ProjectID, "user", "excluded", "", 1)
	require.NoError(t, err)
	require.Equal(t, newLow.CreatedAt, newHigh.CreatedAt)

	page, err := service.ListPage(seed.ProjectID, app.PageOptions{
		Sort: app.SortCreatedAtDescending, Limit: -1,
	})
	require.NoError(t, err)
	assert.Equal(t, []domain.Volume{newHigh, newLow, older, seed}, page.Volumes)
	assert.Equal(t, []domain.Volume{newLow, newHigh, older, seed}, service.List(seed.ProjectID, app.ListFilter{}))

	page, err = service.ListPage(seed.ProjectID, app.PageOptions{
		Sort: app.SortCreatedAtDescending, Limit: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, app.VolumePage{Volumes: []domain.Volume{newHigh}, NextMarker: newHigh.ID}, page)
	page, err = service.ListPage(seed.ProjectID, app.PageOptions{
		Sort: app.SortCreatedAtDescending, Marker: &newHigh.ID, Limit: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, app.VolumePage{Volumes: []domain.Volume{newLow}, NextMarker: newLow.ID}, page)

	selected := "selected"
	for _, offset := range []int{0, 1} {
		page, err = service.ListPage(seed.ProjectID, app.PageOptions{
			Filter: app.ListFilter{Name: &selected}, Sort: app.SortCreatedAtDescending,
			Marker: &newHigh.ID, Offset: offset, Limit: 1,
		})
		require.NoError(t, err)
		want := newLow
		if offset == 1 {
			want = older
		}
		assert.Equal(t, app.VolumePage{Volumes: []domain.Volume{want}, NextMarker: want.ID}, page)
	}

	service.SetUnavailableList(seed.ProjectID, true)
	missing := "missing"
	_, err = service.GetListPage(seed.ProjectID, app.PageOptions{
		Sort: app.SortCreatedAtDescending, Marker: &missing, Limit: 0,
	})
	assert.ErrorIs(t, err, app.ErrVolumeNotFound)
	_, err = service.GetListPage(seed.ProjectID, app.PageOptions{Sort: app.SortCreatedAtDescending, Limit: 0})
	assert.ErrorIs(t, err, app.ErrListUnavailable)
	service.SetUnavailableList("foreign", true)
	_, err = service.GetListPage("foreign", app.PageOptions{
		Sort: app.SortCreatedAtDescending, Marker: &newHigh.ID, Limit: 1,
	})
	assert.ErrorIs(t, err, app.ErrVolumeNotFound)
	_, err = service.GetListPage("foreign", app.PageOptions{Sort: app.SortCreatedAtDescending, Limit: 1})
	assert.ErrorIs(t, err, app.ErrListUnavailable)
}
