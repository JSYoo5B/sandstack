package volume_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/volume"
	domain "github.com/JSYoo5B/sandstack/internal/domain/volume"
)

func TestConcurrentVolumeListsConsumeOneProjectFailure(t *testing.T) {
	seed := domain.Volume{ID: "volume", ProjectID: "owner", State: domain.StateAvailable}
	service := app.New(seed, time.Now, nil)
	baseline, err := service.ListPage(seed.ProjectID, app.PageOptions{Limit: -1})
	require.NoError(t, err)
	service.SetUnavailableList(seed.ProjectID, true)
	service.SetUnavailableList(seed.ProjectID, true)

	const attempts = 16
	type result struct {
		page app.VolumePage
		err  error
	}
	start := make(chan struct{})
	results := make(chan result, attempts)
	for range attempts {
		go func() {
			<-start
			page, err := service.GetListPage(seed.ProjectID, app.PageOptions{Limit: -1})
			results <- result{page, err}
		}()
	}
	close(start)

	failures := 0
	for range attempts {
		response := <-results
		if errors.Is(response.err, app.ErrListUnavailable) {
			failures++
			assert.Empty(t, response.page)
			continue
		}
		assert.NoError(t, response.err)
		assert.Equal(t, baseline, response.page)
	}
	assert.Equal(t, 1, failures)
}

func TestVolumeListFailurePreservesInternalReadsAndDetailFailure(t *testing.T) {
	seed := domain.Volume{ID: "volume", ProjectID: "owner", State: domain.StateAvailable}
	service := app.New(seed, time.Now, nil)
	baseline, err := service.Get(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	service.SetUnavailableList(seed.ProjectID, true)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))

	assert.Equal(t, []domain.Volume{baseline}, service.List(seed.ProjectID, app.ListFilter{}))
	page, err := service.ListPage(seed.ProjectID, app.PageOptions{Limit: -1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Volume{baseline}, page.Volumes)
	other, err := service.GetListPage("other-project", app.PageOptions{Limit: -1})
	require.NoError(t, err)
	assert.Empty(t, other.Volumes)
	current, err := service.Lookup(seed.ProjectID, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, baseline, current)
	_, err = service.Get(seed.ProjectID, seed.ID)
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))

	_, err = service.GetListPage(seed.ProjectID, app.PageOptions{Limit: -1})
	assert.ErrorIs(t, err, app.ErrListUnavailable)
	_, err = service.Get(seed.ProjectID, seed.ID)
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
	page, err = service.GetListPage(seed.ProjectID, app.PageOptions{Limit: -1})
	require.NoError(t, err)
	assert.Equal(t, []domain.Volume{baseline}, page.Volumes)
}

func TestVolumeListFailureValidatesMarkersBeforeConsumption(t *testing.T) {
	seed := domain.Volume{ID: "volume", ProjectID: "owner", State: domain.StateAvailable}
	service := app.New(seed, time.Now, nil)
	for _, test := range []struct {
		project string
		marker  string
		want    error
	}{
		{seed.ProjectID, "", app.ErrVolumeNotFound},
		{seed.ProjectID, "unknown", app.ErrVolumeNotFound},
		{"other-project", seed.ID, app.ErrVolumeNotFound},
	} {
		service.SetUnavailableList(test.project, true)

		_, err := service.GetListPage(test.project, app.PageOptions{Marker: &test.marker, Limit: 0})
		assert.ErrorIs(t, err, test.want)
		_, err = service.GetListPage(test.project, app.PageOptions{Limit: 0})
		assert.ErrorIs(t, err, app.ErrListUnavailable)
	}
}

func TestVolumeListFailureCancellationResetAndEmptyLists(t *testing.T) {
	seed := domain.Volume{ID: "volume", ProjectID: "owner", State: domain.StateAvailable}
	service := app.New(seed, time.Now, nil)
	missingName := "no match"
	for _, test := range []struct {
		filter app.ListFilter
		limit  int
	}{
		{app.ListFilter{}, 0},
		{app.ListFilter{Name: &missingName}, -1},
	} {
		service.SetUnavailableList(seed.ProjectID, true)
		_, err := service.GetListPage(seed.ProjectID, app.PageOptions{Filter: test.filter, Limit: test.limit})
		assert.ErrorIs(t, err, app.ErrListUnavailable)
		page, err := service.GetListPage(seed.ProjectID, app.PageOptions{Filter: test.filter, Limit: test.limit})
		require.NoError(t, err)
		assert.Empty(t, page.Volumes)
	}
	service.SetUnavailableList(seed.ProjectID, true)
	service.SetUnavailableList(seed.ProjectID, false)
	service.SetUnavailableList(seed.ProjectID, false)
	_, err := service.GetListPage(seed.ProjectID, app.PageOptions{Limit: -1})
	require.NoError(t, err)
	service.SetUnavailableList(seed.ProjectID, true)
	service.SetUnavailableList("other-project", true)
	service.Reset()

	for _, project := range []string{seed.ProjectID, "other-project"} {
		_, err := service.GetListPage(project, app.PageOptions{Limit: -1})
		assert.NoError(t, err)
	}
}
