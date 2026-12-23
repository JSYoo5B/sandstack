package network_test

import (
	"errors"
	"net/netip"
	"sync"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newPortListFaultFixture(t *testing.T) (*app.Service, domain.Port, domain.Port, *int) {
	t.Helper()
	service, generated := newNetworkQuotaFixture()
	_, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.42.0.0/29"),
	})
	require.NoError(t, err)
	alpha, err := service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{
		Name: "alpha", Tags: []string{"original"},
	})
	require.NoError(t, err)
	alpha, err = service.BindPort("owner", alpha.ID, "device", "compute:nova")
	require.NoError(t, err)
	beta, err := service.CreatePort("owner", fixtureID(1000), "beta", false, nil)
	require.NoError(t, err)
	return service, alpha, beta, generated
}

func TestPortListUnavailableBaselineRetryLeavesPortsLeasesAndQuotasUnchanged(t *testing.T) {
	service, alpha, _, generated := newPortListFaultFixture(t)
	options := app.PortPageOptions{PageOptions: app.PageOptions{Limit: 1, Sort: []app.SortKey{{Field: "name"}}}}
	baseline, err := service.GetPortListPage("owner", app.PortListFilter{}, options)
	require.NoError(t, err)
	require.Equal(t, []domain.Port{alpha}, baseline.Items)
	beforeIDs := *generated
	beforeQuota := service.QuotaDetails("owner")
	beforePorts := service.ListPorts("owner", app.PortListFilter{})

	service.SetPortListUnavailable("owner", true)
	_, err = service.GetPortListPage("owner", app.PortListFilter{}, options)
	assert.ErrorIs(t, err, app.ErrPortListUnavailable)
	retry, err := service.GetPortListPage("owner", app.PortListFilter{}, options)
	require.NoError(t, err)
	assert.Equal(t, baseline, retry)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, beforeQuota, service.QuotaDetails("owner"))
	assert.Equal(t, beforePorts, service.ListPorts("owner", app.PortListFilter{}))
	retry.Items[0].Tags[0] = "detached"
	current, err := service.GetPort("owner", alpha.ID)
	require.NoError(t, err)
	assert.Equal(t, alpha, current)
	next, err := service.CreatePort("owner", fixtureID(1000), "next-lease", false, nil)
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("10.42.0.4"), next.FixedIP)
}

func TestPortListUnavailableMarkersRequirePortOwnershipAndPreservePending(t *testing.T) {
	service, alpha, beta, _ := newPortListFaultFixture(t)
	_, err := service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), "other"))
	require.NoError(t, err)
	_, err = service.CreatePort("other", fixtureID(1000), "foreign-shared-network", false, nil)
	require.NoError(t, err)
	router, err := service.CreateRouterWithGateway("owner", "gateway", "", true,
		app.RouterGatewayUpdate{NetworkID: fixtureID(2000)})
	require.NoError(t, err)
	require.NotNil(t, router.Gateway)
	service.SetPortListUnavailable("owner", true)
	for _, marker := range []string{fixtureID(999), router.Gateway.PortID} {
		_, err = service.GetPortListPage("owner", app.PortListFilter{}, app.PortPageOptions{
			PageOptions: app.PageOptions{Limit: 1, Marker: marker},
		})
		assert.ErrorIs(t, err, app.ErrPortNotFound)
	}
	filter := app.PortListFilter{Names: []string{beta.Name}}
	options := app.PortPageOptions{PageOptions: app.PageOptions{Limit: 1, Marker: alpha.ID}}
	_, err = service.GetPortListPage("owner", filter, options)
	assert.ErrorIs(t, err, app.ErrPortListUnavailable,
		"an owned anchor remains valid when the result filter excludes it")
	retry, err := service.GetPortListPage("owner", filter, options)
	require.NoError(t, err)
	assert.Equal(t, []domain.Port{beta}, retry.Items)

	service.SetPortListUnavailable("owner", true)
	options = app.PortPageOptions{PageOptions: app.PageOptions{Limit: 0, Marker: "ignored"}}
	_, err = service.GetPortListPage("owner", app.PortListFilter{}, options)
	assert.ErrorIs(t, err, app.ErrPortListUnavailable)
	unpaged, err := service.GetPortListPage("owner", app.PortListFilter{}, options)
	require.NoError(t, err)
	assert.Len(t, unpaged.Items, 3, "the network owner also lists the other project's port")
}

func TestPortListUnavailableEmptyResultsUseCallerProjectAndKeepNetworkFaultSeparate(t *testing.T) {
	service, _, _, _ := newPortListFaultFixture(t)
	for _, filter := range []app.PortListFilter{
		{Names: []string{"no-match"}},
		{ProjectIDs: []string{"other"}},
	} {
		service.SetPortListUnavailable("owner", true)
		_, err := service.GetPortListPage("other", filter, app.PortPageOptions{})
		require.NoError(t, err)
		_, err = service.GetPortListPage("owner", filter, app.PortPageOptions{})
		assert.ErrorIs(t, err, app.ErrPortListUnavailable)
		retry, err := service.GetPortListPage("owner", filter, app.PortPageOptions{})
		require.NoError(t, err)
		assert.Empty(t, retry.Items)
	}

	service.SetUnavailableList("owner", true)
	service.SetPortListUnavailable("owner", true)
	_, err := service.GetPortListPage("owner", app.PortListFilter{}, app.PortPageOptions{})
	assert.ErrorIs(t, err, app.ErrPortListUnavailable)
	_, err = service.GetPortListPage("owner", app.PortListFilter{}, app.PortPageOptions{})
	require.NoError(t, err)
	_, err = service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{})
	assert.ErrorIs(t, err, app.ErrListUnavailable)
}

func TestPortListUnavailableInternalQueriesRemainPure(t *testing.T) {
	service, alpha, _, _ := newPortListFaultFixture(t)
	baseline := service.ListPorts("owner", app.PortListFilter{})
	service.SetPortListUnavailable("owner", true)
	assert.Equal(t, baseline, service.ListPorts("owner", app.PortListFilter{}))
	purePage, err := service.ListPortsPage("owner", app.PortListFilter{}, app.PortPageOptions{})
	require.NoError(t, err)
	assert.Equal(t, baseline, purePage.Items)
	assert.Equal(t, []domain.Port{alpha}, service.DevicePorts("owner", "device"))
	current, err := service.GetPort("owner", alpha.ID)
	require.NoError(t, err)
	assert.Equal(t, alpha, current)
	_, err = service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Len(t, service.AvailableNetworks("owner"), 1)
	assert.Equal(t, []string{"device"}, service.DeviceIDsByFixedIPSubstring("owner", alpha.FixedIP.String()))

	_, err = service.GetPortListPage("owner", app.PortListFilter{}, app.PortPageOptions{})
	assert.ErrorIs(t, err, app.ErrPortListUnavailable)
}

func TestPortListUnavailableArmCancelAndResetAreIdempotent(t *testing.T) {
	service, _, _, generated := newPortListFaultFixture(t)
	service.SetPortListUnavailable("owner", true)
	service.SetPortListUnavailable("owner", true)
	_, err := service.GetPortListPage("owner", app.PortListFilter{}, app.PortPageOptions{})
	assert.ErrorIs(t, err, app.ErrPortListUnavailable)
	_, err = service.GetPortListPage("owner", app.PortListFilter{}, app.PortPageOptions{})
	require.NoError(t, err)
	service.SetPortListUnavailable("owner", true)
	service.SetPortListUnavailable("owner", false)
	service.SetPortListUnavailable("owner", false)
	_, err = service.GetPortListPage("owner", app.PortListFilter{}, app.PortPageOptions{})
	require.NoError(t, err)
	service.SetPortListUnavailable("owner", true)
	service.SetPortListUnavailable("other", true)
	beforeIDs := *generated

	service.Reset()

	for _, project := range []string{"owner", "other"} {
		page, err := service.GetPortListPage(project, app.PortListFilter{}, app.PortPageOptions{})
		require.NoError(t, err)
		assert.Empty(t, page.Items)
	}
	assert.Equal(t, beforeIDs, *generated)
}

func TestPortListUnavailableConcurrentRequestsConsumeExactlyOnce(t *testing.T) {
	service, _, _, _ := newPortListFaultFixture(t)
	baseline, err := service.ListPortsPage("owner", app.PortListFilter{}, app.PortPageOptions{})
	require.NoError(t, err)
	service.SetPortListUnavailable("owner", true)
	type result struct {
		page app.Page[domain.Port]
		err  error
	}
	results := make(chan result, 16)
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			page, err := service.GetPortListPage("owner", app.PortListFilter{}, app.PortPageOptions{})
			results <- result{page: page, err: err}
		})
	}
	workers.Wait()
	close(results)

	failed, succeeded := 0, 0
	for result := range results {
		if errors.Is(result.err, app.ErrPortListUnavailable) {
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
