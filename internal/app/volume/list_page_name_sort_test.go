package volume_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func TestVolumeNameSortUsesTupleMarkersAndReappliesOffset(t *testing.T) {
	initial := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := initial.Add(time.Hour)
	seed := domain.Volume{
		ID: "ffffffff-0000-4000-8000-000000000000", ProjectID: "owner", CreatedAt: initial,
		Name: domain.NullableText{Value: "zeta", Valid: true}, State: domain.StateAvailable,
	}
	ids := []string{
		"90000000-0000-4000-8000-000000000000",
		"10000000-0000-4000-8000-000000000000",
		"30000000-0000-4000-8000-000000000000",
		"50000000-0000-4000-8000-000000000000",
		"60000000-0000-4000-8000-000000000000",
	}
	service := app.New(seed, func() time.Time { return now }, func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	older, err := service.Create(seed.ProjectID, "user", "alpha", "", 1)
	require.NoError(t, err)
	now = now.Add(time.Hour)
	low, err := service.Create(seed.ProjectID, "user", "alpha", "", 1)
	require.NoError(t, err)
	high, err := service.Create(seed.ProjectID, "user", "alpha", "", 1)
	require.NoError(t, err)
	require.Equal(t, low.CreatedAt, high.CreatedAt)
	now = now.Add(time.Hour)
	beta, err := service.Create(seed.ProjectID, "user", "beta", "", 1)
	require.NoError(t, err)
	foreign, err := service.Create("foreign", "other-user", "alpha", "", 1)
	require.NoError(t, err)
	for _, test := range []struct {
		order app.SortOrder
		want  []domain.Volume
	}{
		{app.SortNameAscending, []domain.Volume{older, low, high, beta, seed}},
		{app.SortNameDescending, []domain.Volume{seed, beta, high, low, older}},
	} {
		page, err := service.ListPage(seed.ProjectID, app.PageOptions{Sort: test.order, Limit: -1})
		require.NoError(t, err)
		assert.Equal(t, test.want, page.Volumes)
		var marker *string
		for _, expected := range test.want {
			page, err = service.ListPage(seed.ProjectID, app.PageOptions{
				Sort: test.order, Marker: marker, Limit: 1,
			})
			require.NoError(t, err)
			assert.Equal(t, app.VolumePage{Volumes: []domain.Volume{expected}, NextMarker: expected.ID}, page)
			id := expected.ID
			marker = &id
		}
		page, err = service.ListPage(seed.ProjectID, app.PageOptions{Sort: test.order, Marker: marker, Limit: 1})
		require.NoError(t, err)
		assert.Empty(t, page.Volumes)
		assert.Empty(t, page.NextMarker)
	}
	assert.Equal(t, []domain.Volume{low, high, beta, older, seed}, service.List(seed.ProjectID, app.ListFilter{}))
	created, err := service.ListPage(seed.ProjectID, app.PageOptions{Sort: app.SortCreatedAtDescending, Limit: -1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Volume{beta, high, low, older, seed}, created.Volumes)
	alpha := "alpha"
	for _, test := range []struct {
		order app.SortOrder
		want  []domain.Volume
	}{
		{app.SortNameAscending, []domain.Volume{}},
		{app.SortNameDescending, []domain.Volume{high, low, older}},
	} {
		page, err := service.ListPage(seed.ProjectID, app.PageOptions{
			Filter: app.ListFilter{Name: &alpha}, Sort: test.order, Marker: &beta.ID, Limit: -1,
		})
		require.NoError(t, err)
		assert.Equal(t, test.want, page.Volumes)
	}
	var marker *string
	for _, expected := range []domain.Volume{low, beta} {
		page, err := service.ListPage(seed.ProjectID, app.PageOptions{
			Sort: app.SortNameAscending, Marker: marker, Offset: 1, Limit: 1,
		})
		require.NoError(t, err)
		assert.Equal(t, app.VolumePage{Volumes: []domain.Volume{expected}, NextMarker: expected.ID}, page)
		id := expected.ID
		marker = &id
	}
	page, err := service.ListPage(seed.ProjectID, app.PageOptions{
		Sort: app.SortNameAscending, Marker: marker, Offset: 1, Limit: 1,
	})
	require.NoError(t, err)
	assert.Empty(t, page.Volumes)
	_, err = service.ListPage(seed.ProjectID, app.PageOptions{
		Sort: app.SortNameAscending, Marker: &foreign.ID, Limit: 1,
	})
	assert.ErrorIs(t, err, app.ErrVolumeNotFound)
}
