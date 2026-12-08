package network_test

import (
	"errors"
	"sync"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNetworkListUnavailableBaselineFailureRetryPreservesPageAndState(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	_, err := service.Create("owner", "beta", false)
	require.NoError(t, err)
	_, err = service.Create("owner", "alpha", false)
	require.NoError(t, err)
	filter := app.ListFilter{ProjectIDs: []string{"owner"}}
	options := app.NetworkPageOptions{PageOptions: app.PageOptions{Limit: 1}, Order: app.NetworkOrderNameAscending}
	baseline, err := service.GetListPage("owner", filter, options)
	require.NoError(t, err)
	require.Len(t, baseline.Items, 1)
	assert.Equal(t, "alpha", baseline.Items[0].Name)
	beforeIDs := *generated
	beforeQuota := service.QuotaDetails("owner")

	service.SetUnavailableList("owner", true)
	_, err = service.GetListPage("owner", filter, options)
	assert.ErrorIs(t, err, app.ErrListUnavailable)
	retry, err := service.GetListPage("owner", filter, options)
	require.NoError(t, err)
	assert.Equal(t, baseline, retry)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, beforeQuota, service.QuotaDetails("owner"))

	retry.Items[0].Name = "detached"
	current, err := service.GetListPage("owner", filter, options)
	require.NoError(t, err)
	assert.Equal(t, baseline, current)
}

func TestNetworkListUnavailableInvalidMarkersPreservePendingFailure(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	foreign, err := service.Create("other", "private", false)
	require.NoError(t, err)
	service.SetUnavailableList("owner", true)
	for _, marker := range []string{fixtureID(999), foreign.ID} {
		_, err = service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{
			PageOptions: app.PageOptions{Limit: 1, Marker: marker},
		})
		assert.ErrorIs(t, err, app.ErrNetworkNotFound)
	}
	_, err = service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{
		PageOptions: app.PageOptions{Limit: 1, Marker: fixtureID(1000)},
	})
	assert.ErrorIs(t, err, app.ErrListUnavailable)
	_, err = service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{})
	require.NoError(t, err)

	service.SetUnavailableList("owner", true)
	_, err = service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{
		PageOptions: app.PageOptions{Limit: 0, Marker: "ignored"},
	})
	assert.ErrorIs(t, err, app.ErrListUnavailable)
	unpaged, err := service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{
		PageOptions: app.PageOptions{Limit: 0, Marker: "ignored"},
	})
	require.NoError(t, err)
	assert.Len(t, unpaged.Items, 2, "limit zero retains existing unpaginated behavior")
}

func TestNetworkListUnavailableValidEmptyAndForeignFiltersConsumeCallerFault(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	for _, filter := range []app.ListFilter{
		{Names: []string{"no-match"}},
		{ProjectIDs: []string{"other"}},
	} {
		service.SetUnavailableList("owner", true)
		_, err := service.GetListPage("other", filter, app.NetworkPageOptions{})
		require.NoError(t, err, "another requesting project cannot consume the owner's failure")
		_, err = service.GetListPage("owner", filter, app.NetworkPageOptions{})
		assert.ErrorIs(t, err, app.ErrListUnavailable)
		retry, err := service.GetListPage("owner", filter, app.NetworkPageOptions{})
		require.NoError(t, err)
		assert.Empty(t, retry.Items)
	}
}

func TestNetworkListUnavailableInternalQueriesAndDetailFaultsAreIndependent(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	baseline := service.List("owner", app.ListFilter{})
	service.SetUnavailableList("owner", true)
	assert.Equal(t, baseline, service.List("owner", app.ListFilter{}))
	purePage, err := service.ListNetworksPage("owner", app.ListFilter{}, app.NetworkPageOptions{})
	require.NoError(t, err)
	assert.Equal(t, baseline, purePage.Items)
	assert.Len(t, service.AvailableNetworks("owner"), 1)
	_, err = service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	require.NoError(t, service.SetStaleDetail(fixtureID(1000), true))
	require.NoError(t, service.SetUnavailableDetail(fixtureID(1000), true))
	name := "live"
	_, err = service.Update("owner", fixtureID(1000), app.NetworkUpdate{Name: &name})
	require.NoError(t, err)

	_, err = service.GetDetail("owner", fixtureID(1000))
	assert.ErrorIs(t, err, app.ErrDetailUnavailable)
	stale, err := service.GetDetail("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Equal(t, "seed", stale.Name)
	_, err = service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{})
	assert.ErrorIs(t, err, app.ErrListUnavailable)
	livePage, err := service.GetListPage("owner", app.ListFilter{IDs: []string{fixtureID(1000)}}, app.NetworkPageOptions{})
	require.NoError(t, err)
	require.Len(t, livePage.Items, 1)
	assert.Equal(t, name, livePage.Items[0].Name)
}

func TestNetworkListUnavailableControlsAreIdempotentAndResetAllProjects(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	service.SetUnavailableList("owner", true)
	service.SetUnavailableList("owner", true)
	_, err := service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{})
	assert.ErrorIs(t, err, app.ErrListUnavailable)
	_, err = service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{})
	require.NoError(t, err)
	service.SetUnavailableList("owner", true)
	service.SetUnavailableList("owner", false)
	service.SetUnavailableList("owner", false)
	_, err = service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{})
	require.NoError(t, err)
	for _, project := range []string{"owner", "other"} {
		service.SetUnavailableList(project, true)
	}
	beforeIDs := *generated

	service.Reset()

	for _, project := range []string{"owner", "other"} {
		_, err = service.GetListPage(project, app.ListFilter{}, app.NetworkPageOptions{})
		require.NoError(t, err)
	}
	assert.Equal(t, beforeIDs, *generated)
}

func TestNetworkListUnavailableConcurrentRequestsConsumeExactlyOnce(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	baseline, err := service.ListNetworksPage("owner", app.ListFilter{}, app.NetworkPageOptions{})
	require.NoError(t, err)
	service.SetUnavailableList("owner", true)
	type result struct {
		page app.Page[domain.Network]
		err  error
	}
	results := make(chan result, 16)
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			page, err := service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{})
			results <- result{page: page, err: err}
		})
	}
	workers.Wait()
	close(results)

	failed, succeeded := 0, 0
	for result := range results {
		if errors.Is(result.err, app.ErrListUnavailable) {
			failed++
			continue
		}
		require.NoError(t, result.err)
		assert.Equal(t, baseline, result.page)
		succeeded++
	}
	assert.Equal(t, 1, failed)
	assert.Equal(t, 15, succeeded)
}
