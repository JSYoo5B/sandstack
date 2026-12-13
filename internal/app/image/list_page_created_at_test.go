package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/db/sqlalchemy/api.py#L541-L554
func TestImageCreatedAtComparisonsReuseMicrosecondSemanticsWithoutUpdateFallback(t *testing.T) {
	stamp := time.Date(2026, 12, 3, 4, 5, 6, 123456789, time.UTC)
	seed := domain.Image{ID: "seed", ProjectID: "owner", CreatedAt: stamp, UpdatedAt: stamp.Add(time.Hour)}
	service := app.New(seed, func() time.Time { return stamp }, "", nil)
	thresholds := []time.Time{
		stamp.Add(-time.Microsecond),
		time.Date(2026, 12, 3, 6, 5, 6, 123456001, time.FixedZone("offset", 2*60*60)),
		stamp.Add(time.Microsecond),
	}
	for _, tc := range []struct {
		name       string
		comparison app.DateComparison
		matches    [3]bool
	}{
		{"equal", app.DateEqual, [3]bool{false, true, false}},
		{"not equal", app.DateNotEqual, [3]bool{true, false, true}},
		{"greater", app.DateGreaterThan, [3]bool{true, false, false}},
		{"greater or equal", app.DateGreaterThanOrEqual, [3]bool{true, true, false}},
		{"less", app.DateLessThan, [3]bool{false, false, true}},
		{"less or equal", app.DateLessThanOrEqual, [3]bool{false, true, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, threshold := range thresholds {
				filter := app.ListFilter{CreatedAt: &app.DateFilter{Comparison: tc.comparison, Value: threshold}}
				assert.Equal(t, tc.matches[i], len(service.List("owner", filter)) == 1)
			}
			unknown := app.New(domain.Image{ID: "unknown", ProjectID: "owner", UpdatedAt: stamp}, func() time.Time { return stamp }, "", nil)
			assert.Empty(t, unknown.List("owner", app.ListFilter{
				CreatedAt: &app.DateFilter{Comparison: tc.comparison, Value: stamp},
			}))
		})
	}
	current, err := service.Get("owner", seed.ID)
	require.NoError(t, err)
	assert.Equal(t, stamp, current.CreatedAt)
}

func TestImageCreatedAndUpdatedFiltersConjoinWithoutChangingCreationSelection(t *testing.T) {
	now := time.Date(2026, 12, 3, 4, 5, 6, 0, time.UTC)
	seed := domain.Image{
		ID: "seed", ProjectID: "owner", CreatedAt: now, UpdatedAt: now, Visibility: domain.VisibilityPrivate,
	}
	service := app.New(seed, func() time.Time { return now }, "", func() string {
		return "10000000-0000-4000-8000-000000000001"
	})
	creation := now
	now = now.Add(time.Hour)
	newer, err := service.Create("owner", app.CreateOptions{Name: "newer"})
	require.NoError(t, err)
	filter := app.ListFilter{CreatedAt: &app.DateFilter{Comparison: app.DateEqual, Value: creation}}
	assert.Equal(t, []domain.Image{seed}, service.List("owner", filter))
	assert.Empty(t, service.List("foreign", filter))
	updateCheckpoint := now
	filter.UpdatedAt = &app.DateFilter{Comparison: app.DateGreaterThanOrEqual, Value: updateCheckpoint}
	assert.Empty(t, service.List("owner", filter))
	now = now.Add(time.Hour)
	name := "changed"
	updated, err := service.Update(asMember("owner"), seed.ID, app.ImageUpdate{Name: &name})
	require.NoError(t, err)
	assert.Equal(t, creation, updated.CreatedAt)
	assert.Equal(t, now, updated.UpdatedAt)
	assert.Equal(t, []domain.Image{updated}, service.List("owner", filter))
	filter.Names = map[string]struct{}{name: {}}
	assert.Equal(t, []domain.Image{updated}, service.List("owner", filter))
	filter.Names = nil
	filter.CreatedAt.Comparison = app.DateGreaterThanOrEqual
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	page, err := service.ListPage("owner", app.PageOptions{Filter: filter, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Image{newer}, page.Images)
	page, err = service.ListPage("owner", app.PageOptions{Filter: filter, Marker: &newer.ID, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Image{updated}, page.Images)
	_, err = service.GetDetail(asMember("owner"), seed.ID)
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
}
