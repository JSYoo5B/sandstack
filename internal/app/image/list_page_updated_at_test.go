package image_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/image"
	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

// https://github.com/openstack/glance/blob/3db7567fd77bad31d5fb2d484c7b8f6ff64eb8ef/glance/common/utils.py#L825-L852
func TestImageUpdatedAtComparisonsUseMicrosecondPrecisionAndExcludeNull(t *testing.T) {
	stamp := time.Date(2026, 12, 3, 4, 5, 6, 123456789, time.UTC)
	seed := domain.Image{ID: "seed", ProjectID: "owner", CreatedAt: stamp.Add(time.Hour), UpdatedAt: stamp}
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
				filter := app.ListFilter{UpdatedAt: &app.DateFilter{Comparison: tc.comparison, Value: threshold}}
				assert.Equal(t, tc.matches[i], len(service.List("owner", filter)) == 1)
			}
			null := app.New(domain.Image{ID: "null", ProjectID: "owner", CreatedAt: stamp}, func() time.Time { return stamp }, "", nil)
			assert.Empty(t, null.List("owner", app.ListFilter{
				UpdatedAt: &app.DateFilter{Comparison: tc.comparison, Value: stamp},
			}))
		})
	}
	current, err := service.Get("owner", seed.ID)
	require.NoError(t, err)
	assert.Equal(t, stamp, current.UpdatedAt)
}

func TestImageUpdatedAtPollingTracksMutationWithoutChangingOrderOrConsumingFaults(t *testing.T) {
	now := time.Date(2026, 12, 3, 4, 5, 6, 0, time.UTC)
	seed := domain.Image{ID: "seed", ProjectID: "owner", CreatedAt: now, UpdatedAt: now, Visibility: domain.VisibilityPrivate}
	ids := []string{"10000000-0000-4000-8000-000000000001", "10000000-0000-4000-8000-000000000002"}
	service := app.New(seed, func() time.Time { return now }, "", func() string {
		id := ids[0]
		ids = ids[1:]
		return id
	})
	now = now.Add(time.Hour)
	checkpoint := now
	newer, err := service.Create("owner", app.CreateOptions{Name: "newer"})
	require.NoError(t, err)
	_, err = service.Create("foreign", app.CreateOptions{Name: "private"})
	require.NoError(t, err)
	owner := "owner"
	filter := app.ListFilter{Owner: &owner, UpdatedAt: &app.DateFilter{Comparison: app.DateGreaterThanOrEqual, Value: checkpoint}}
	assert.Equal(t, []domain.Image{newer}, service.List("owner", filter))
	assert.Empty(t, service.List("foreign", filter))
	now = now.Add(time.Hour)
	name := "changed"
	updated, err := service.Update(asMember("owner"), seed.ID, app.ImageUpdate{Name: &name})
	require.NoError(t, err)
	assert.Equal(t, []domain.Image{newer, updated}, service.List("owner", filter))
	filter.Names = map[string]struct{}{name: {}}
	assert.Equal(t, []domain.Image{updated}, service.List("owner", filter))
	filter.Names = nil
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	service.SetUnavailableList("owner", true)
	page, err := service.ListPage("owner", app.PageOptions{Filter: filter, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Image{newer}, page.Images)
	page, err = service.ListPage("owner", app.PageOptions{Filter: filter, Marker: &newer.ID, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Image{updated}, page.Images)
	_, err = service.GetListPage(asMember("owner"), app.PageOptions{Filter: filter, Limit: 1})
	assert.ErrorIs(t, err, app.ErrListUnavailable)
	retry, err := service.GetListPage(asMember("owner"), app.PageOptions{Filter: filter, Limit: 1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Image{newer}, retry.Images)
	_, err = service.GetDetail(asMember("owner"), seed.ID)
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
	current, err := service.GetDetail(asMember("owner"), seed.ID)
	require.NoError(t, err)
	assert.Equal(t, updated, current)
}
