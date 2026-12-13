package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// Glance appends ID with the selected direction and uses the same strict tuple
// comparison to select records after the marker.
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L672-L680
// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L730-L739
func TestOldestImagePagesUseAscendingCreationTimeAndIDTies(t *testing.T) {
	initial := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := initial.Add(time.Hour)
	seed := domain.Image{
		ID: "ffffffff-0000-4000-8000-000000000000", ProjectID: "owner",
		CreatedAt: initial, Visibility: domain.VisibilityPrivate,
	}
	ids := []string{
		"90000000-0000-4000-8000-000000000000",
		"10000000-0000-4000-8000-000000000000",
		"30000000-0000-4000-8000-000000000000",
	}
	service := app.New(seed, func() time.Time { return now }, "", func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	older, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "excluded"})
	require.NoError(t, err)
	now = now.Add(time.Hour)
	newLow, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "selected"})
	require.NoError(t, err)
	newHigh, err := service.Create(seed.ProjectID, app.CreateOptions{Name: "selected"})
	require.NoError(t, err)
	require.Equal(t, newLow.CreatedAt, newHigh.CreatedAt)
	page, err := service.ListPage(seed.ProjectID, app.PageOptions{Sort: app.SortCreatedAtAscending, Limit: -1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Image{seed, older, newLow, newHigh}, page.Images)
	assert.Equal(t, []domain.Image{newHigh, newLow, older, seed}, service.List(seed.ProjectID, app.ListFilter{}))

	selected := "selected"
	options := app.PageOptions{
		Filter: app.ListFilter{Names: map[string]struct{}{selected: {}}}, Marker: &older.ID,
		Sort: app.SortCreatedAtAscending, Limit: 1,
	}
	page, err = service.ListPage(seed.ProjectID, options)
	require.NoError(t, err)
	assert.Equal(t, app.ImagePage{Images: []domain.Image{newLow}, NextMarker: newLow.ID}, page)
	options.Marker = &newLow.ID
	page, err = service.ListPage(seed.ProjectID, options)
	require.NoError(t, err)
	assert.Equal(t, app.ImagePage{Images: []domain.Image{newHigh}, NextMarker: newHigh.ID}, page)
	options.Marker = &newHigh.ID
	page, err = service.ListPage(seed.ProjectID, options)
	require.NoError(t, err)
	assert.Empty(t, page.Images)
	assert.Empty(t, page.NextMarker)

	for _, test := range []struct {
		project string
		marker  string
		want    error
	}{
		{seed.ProjectID, "missing", app.ErrImageNotFound},
		{"foreign", seed.ID, app.ErrImageMarkerForbidden},
	} {
		service.SetUnavailableList(test.project, true)
		_, err = service.GetListPage(asMember(test.project), app.PageOptions{
			Sort: app.SortCreatedAtAscending, Marker: &test.marker, Limit: 0,
		})
		assert.ErrorIs(t, err, test.want)
		_, err = service.GetListPage(asMember(test.project), app.PageOptions{Sort: app.SortCreatedAtAscending, Limit: 0})
		assert.ErrorIs(t, err, app.ErrListUnavailable)
	}
}
