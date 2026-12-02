package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

func TestImageNameSortUsesCreationAndIDTiesForOrderAndMarkers(t *testing.T) {
	initial := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := initial.Add(time.Hour)
	seed := domain.Image{
		ID: "ffffffff-0000-4000-8000-000000000000", Name: "zeta", ProjectID: "owner",
		CreatedAt: initial, Visibility: domain.VisibilityPrivate,
	}
	ids := []string{
		"90000000-0000-4000-8000-000000000000",
		"10000000-0000-4000-8000-000000000000",
		"30000000-0000-4000-8000-000000000000",
		"50000000-0000-4000-8000-000000000000",
	}
	service := app.New(seed, func() time.Time { return now }, "", func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	older, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "alpha"})
	require.NoError(t, err)
	now = now.Add(time.Hour)
	low, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "alpha"})
	require.NoError(t, err)
	high, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "alpha"})
	require.NoError(t, err)
	require.Equal(t, low.CreatedAt, high.CreatedAt)
	now = now.Add(time.Hour)
	beta, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "beta"})
	require.NoError(t, err)
	for _, test := range []struct {
		order app.SortOrder
		want  []domain.Image
	}{
		{app.SortNameAscending, []domain.Image{older, low, high, beta, seed}},
		{app.SortNameDescending, []domain.Image{seed, beta, high, low, older}},
	} {
		page, err := service.ListPage(seed.ProjectID, app.PageOptions{Sort: test.order, Limit: -1})
		require.NoError(t, err)
		assert.Equal(t, test.want, page.Images)
		var marker *string
		for _, expected := range test.want {
			page, err = service.ListPage(seed.ProjectID, app.PageOptions{
				Sort: test.order, Marker: marker, Limit: 1,
			})
			require.NoError(t, err)
			assert.Equal(t, app.ImagePage{Images: []domain.Image{expected}, NextMarker: expected.ID}, page)
			id := expected.ID
			marker = &id
		}
		page, err = service.ListPage(seed.ProjectID, app.PageOptions{Sort: test.order, Marker: marker, Limit: 1})
		require.NoError(t, err)
		assert.Empty(t, page.Images)
		assert.Empty(t, page.NextMarker)
	}
	assert.Equal(t, []domain.Image{beta, high, low, older, seed}, service.List(seed.ProjectID, app.ListFilter{}))
	for _, test := range []struct {
		order app.SortOrder
		want  []domain.Image
	}{
		{app.SortNameAscending, []domain.Image{seed}},
		{app.SortNameDescending, []domain.Image{high, low, older}},
	} {
		page, err := service.ListPage(seed.ProjectID, app.PageOptions{
			Filter: app.ListFilter{Names: map[string]struct{}{"alpha": {}, "zeta": {}}},
			Sort:   test.order, Marker: &beta.ID, Limit: -1,
		})
		require.NoError(t, err)
		assert.Equal(t, test.want, page.Images)
	}
}
