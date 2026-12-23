package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

// https://github.com/openstack/cinder/blob/e0d047d05006cf2b9e14dc6ce782a58f3bd553f1/cinder/db/api.py#L3158-L3229
func TestOldestVolumePagesUseAscendingCreationAndIDTuples(t *testing.T) {
	initial := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := initial.Add(time.Hour)
	seed := domain.Volume{
		ID: "ffffffff-0000-4000-8000-000000000000", ProjectID: "owner",
		CreatedAt: initial, State: domain.StateAvailable,
	}
	ids := []string{
		"90000000-0000-4000-8000-000000000000",
		"10000000-0000-4000-8000-000000000000",
		"30000000-0000-4000-8000-000000000000",
		"50000000-0000-4000-8000-000000000000",
	}
	service := app.New(seed, func() time.Time { return now }, func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	older, err := service.Create("owner", "user", "selected", "", 1)
	require.NoError(t, err)
	now = now.Add(time.Hour)
	low, err := service.Create("owner", "user", "selected", "", 1)
	require.NoError(t, err)
	high, err := service.Create("owner", "user", "excluded", "", 1)
	require.NoError(t, err)
	foreign, err := service.Create("foreign", "user", "selected", "", 1)
	require.NoError(t, err)
	want := []domain.Volume{seed, older, low, high}
	var marker *string
	for _, expected := range want {
		page, err := service.ListPage("owner", app.PageOptions{
			Sort: app.SortCreatedAtAscending, Marker: marker, Limit: 1,
		})
		require.NoError(t, err)
		assert.Equal(t, app.VolumePage{Volumes: []domain.Volume{expected}, NextMarker: expected.ID}, page)
		id := expected.ID
		marker = &id
	}
	page, err := service.ListPage("owner", app.PageOptions{Sort: app.SortCreatedAtAscending, Marker: marker, Limit: 1})
	require.NoError(t, err)
	assert.Empty(t, page.Volumes)
	assert.Empty(t, page.NextMarker)
	name := "selected"
	page, err = service.ListPage("owner", app.PageOptions{
		Filter: app.ListFilter{Name: &name}, Sort: app.SortCreatedAtAscending, Marker: &seed.ID, Offset: 1, Limit: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, app.VolumePage{Volumes: []domain.Volume{low}, NextMarker: low.ID}, page)
	page, err = service.ListPage("owner", app.PageOptions{
		Filter: app.ListFilter{Name: &name}, Sort: app.SortCreatedAtAscending, Marker: &high.ID, Limit: -1,
	})
	require.NoError(t, err)
	assert.Empty(t, page.Volumes)
	assert.Equal(t, []domain.Volume{low, high, older, seed}, service.List("owner", app.ListFilter{}))
	newest, err := service.ListPage("owner", app.PageOptions{Sort: app.SortCreatedAtDescending, Limit: -1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Volume{high, low, older, seed}, newest.Volumes)
	service.SetUnavailableList("owner", true)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	_, err = service.ListPage("owner", app.PageOptions{Sort: app.SortCreatedAtAscending, Marker: &foreign.ID})
	assert.NoError(t, err)
	for _, invalid := range []string{"missing", ""} {
		_, err = service.GetListPage("owner", app.PageOptions{Sort: app.SortCreatedAtAscending, Marker: &invalid, Limit: 0})
		assert.ErrorIs(t, err, app.ErrVolumeNotFound)
	}
	page, err = service.ListPage("owner", app.PageOptions{Sort: app.SortCreatedAtAscending, Limit: -1})
	require.NoError(t, err)
	assert.Equal(t, want, page.Volumes)
	_, err = service.GetListPage("owner", app.PageOptions{Sort: app.SortCreatedAtAscending, Limit: 1})
	assert.ErrorIs(t, err, app.ErrListUnavailable)
	page, err = service.GetListPage("owner", app.PageOptions{Sort: app.SortCreatedAtAscending, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Volume{seed}, page.Volumes)
	_, err = service.Get("owner", seed.ID)
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
}
