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

func newSubnetListFaultFixture(t *testing.T) (*app.Service, domain.Subnet, domain.Subnet, *int) {
	t.Helper()
	service, generated := newNetworkQuotaFixture()
	alpha, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
		Name: "alpha", CIDR: netip.MustParsePrefix("10.42.0.0/29"),
		DNSNameservers: []netip.Addr{netip.MustParseAddr("192.0.2.53")},
	})
	require.NoError(t, err)
	beta, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
		Name: "beta", CIDR: netip.MustParsePrefix("10.42.1.0/29"),
	})
	require.NoError(t, err)
	return service, alpha, beta, generated
}

func TestSubnetListUnavailableBaselineRetryLeavesMetadataQuotasAndIPsUnchanged(t *testing.T) {
	service, alpha, _, generated := newSubnetListFaultFixture(t)
	filter := app.SubnetListFilter{ProjectIDs: []string{"owner"}}
	options := app.SubnetPageOptions{PageOptions: app.PageOptions{Limit: 1, Sort: []app.SortKey{{Field: "name"}}}}
	baseline, err := service.GetSubnetListPage("owner", filter, options)
	require.NoError(t, err)
	require.Equal(t, []domain.Subnet{alpha}, baseline.Items)
	beforeIDs := *generated
	beforeQuota := service.QuotaDetails("owner")
	beforeNetwork, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)

	service.SetSubnetListUnavailable("owner", true)
	_, err = service.GetSubnetListPage("owner", filter, options)
	assert.ErrorIs(t, err, app.ErrSubnetListUnavailable)
	retry, err := service.GetSubnetListPage("owner", filter, options)
	require.NoError(t, err)
	assert.Equal(t, baseline, retry)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, beforeQuota, service.QuotaDetails("owner"))
	afterNetwork, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Equal(t, beforeNetwork, afterNetwork)
	retry.Items[0].DNSNameservers[0] = netip.MustParseAddr("198.51.100.53")
	current, err := service.GetSubnet("owner", alpha.ID)
	require.NoError(t, err)
	assert.Equal(t, alpha, current)
	port, err := service.CreatePort("owner", fixtureID(1000), "first-lease", false, &alpha.ID)
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("10.42.0.2"), port.FixedIP)
}

func TestSubnetListUnavailableIgnoredMarkersConsumePendingFault(t *testing.T) {
	service, _, _, _ := newSubnetListFaultFixture(t)
	hiddenNetwork, err := service.Create("other", "private", false)
	require.NoError(t, err)
	hidden, err := service.CreateSubnet("other", hiddenNetwork.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("198.51.100.0/29"),
	})
	require.NoError(t, err)
	for _, options := range []app.SubnetPageOptions{
		{PageOptions: app.PageOptions{Limit: 1, Marker: fixtureID(999)}},
		{PageOptions: app.PageOptions{Limit: 1, Marker: hidden.ID}},
		{PageOptions: app.PageOptions{Limit: 1, Marker: hidden.ID, Reverse: true}},
		{PageOptions: app.PageOptions{Limit: 0, Marker: fixtureID(999)}},
	} {
		baseline := service.ListSubnetsPage("owner", app.SubnetListFilter{}, options)
		service.SetSubnetListUnavailable("owner", true)
		_, err = service.GetSubnetListPage("owner", app.SubnetListFilter{}, options)
		assert.ErrorIs(t, err, app.ErrSubnetListUnavailable)
		retry, err := service.GetSubnetListPage("owner", app.SubnetListFilter{}, options)
		require.NoError(t, err)
		assert.Equal(t, baseline, retry)
	}
}

func TestSubnetListUnavailableSharedFilteredMarkerRetainsPagingSemantics(t *testing.T) {
	service, alpha, beta, _ := newSubnetListFaultFixture(t)
	_, err := service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), "other"))
	require.NoError(t, err)
	_, err = service.GetSubnet("other", alpha.ID)
	require.NoError(t, err)
	filter := app.SubnetListFilter{Names: []string{beta.Name}}
	options := app.SubnetPageOptions{PageOptions: app.PageOptions{Limit: 1, Marker: alpha.ID}}
	baseline := service.ListSubnetsPage("other", filter, options)
	require.Equal(t, []domain.Subnet{beta}, baseline.Items)
	service.SetSubnetListUnavailable("other", true)

	_, err = service.GetSubnetListPage("other", filter, options)
	assert.ErrorIs(t, err, app.ErrSubnetListUnavailable)
	retry, err := service.GetSubnetListPage("other", filter, options)
	require.NoError(t, err)
	assert.Equal(t, baseline, retry)
}

func TestSubnetListUnavailableCallerIsolationAndOtherListFaults(t *testing.T) {
	service, _, _, _ := newSubnetListFaultFixture(t)
	for _, filter := range []app.SubnetListFilter{
		{Names: []string{"no-match"}},
		{ProjectIDs: []string{"other"}},
	} {
		service.SetSubnetListUnavailable("owner", true)
		_, err := service.GetSubnetListPage("other", filter, app.SubnetPageOptions{})
		require.NoError(t, err)
		_, err = service.GetSubnetListPage("owner", filter, app.SubnetPageOptions{})
		assert.ErrorIs(t, err, app.ErrSubnetListUnavailable)
		retry, err := service.GetSubnetListPage("owner", filter, app.SubnetPageOptions{})
		require.NoError(t, err)
		assert.Empty(t, retry.Items)
	}
	service.SetUnavailableList("owner", true)
	service.SetPortListUnavailable("owner", true)
	service.SetSubnetListUnavailable("owner", true)
	_, err := service.GetSubnetListPage("owner", app.SubnetListFilter{}, app.SubnetPageOptions{})
	assert.ErrorIs(t, err, app.ErrSubnetListUnavailable)
	_, err = service.GetSubnetListPage("owner", app.SubnetListFilter{}, app.SubnetPageOptions{})
	require.NoError(t, err)
	_, err = service.GetPortListPage("owner", app.PortListFilter{}, app.PortPageOptions{})
	assert.ErrorIs(t, err, app.ErrPortListUnavailable)
	_, err = service.GetListPage("owner", app.ListFilter{}, app.NetworkPageOptions{})
	assert.ErrorIs(t, err, app.ErrListUnavailable)
}

func TestSubnetListUnavailableInternalQueriesAndIPAMRemainIndependent(t *testing.T) {
	service, alpha, _, _ := newSubnetListFaultFixture(t)
	baseline := service.ListSubnets("owner", app.SubnetListFilter{})
	service.SetSubnetListUnavailable("owner", true)
	assert.Equal(t, baseline, service.ListSubnets("owner", app.SubnetListFilter{}))
	assert.Equal(t, baseline, service.ListSubnetsPage("owner", app.SubnetListFilter{}, app.SubnetPageOptions{}).Items)
	current, err := service.GetSubnet("owner", alpha.ID)
	require.NoError(t, err)
	assert.Equal(t, alpha, current)
	assert.Len(t, service.AvailableNetworks("owner"), 1)
	port, err := service.CreatePort("owner", fixtureID(1000), "internal-ipam", false, &alpha.ID)
	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("10.42.0.2"), port.FixedIP)

	_, err = service.GetSubnetListPage("owner", app.SubnetListFilter{}, app.SubnetPageOptions{})
	assert.ErrorIs(t, err, app.ErrSubnetListUnavailable)
	page, err := service.GetSubnetListPage("owner", app.SubnetListFilter{}, app.SubnetPageOptions{})
	require.NoError(t, err)
	assert.Equal(t, baseline, page.Items)
}

func TestSubnetListUnavailableIdempotentControlsAndReset(t *testing.T) {
	service, _, _, generated := newSubnetListFaultFixture(t)
	service.SetSubnetListUnavailable("owner", true)
	service.SetSubnetListUnavailable("owner", true)
	_, err := service.GetSubnetListPage("owner", app.SubnetListFilter{}, app.SubnetPageOptions{})
	assert.ErrorIs(t, err, app.ErrSubnetListUnavailable)
	_, err = service.GetSubnetListPage("owner", app.SubnetListFilter{}, app.SubnetPageOptions{})
	require.NoError(t, err)
	service.SetSubnetListUnavailable("owner", true)
	service.SetSubnetListUnavailable("owner", false)
	service.SetSubnetListUnavailable("owner", false)
	_, err = service.GetSubnetListPage("owner", app.SubnetListFilter{}, app.SubnetPageOptions{})
	require.NoError(t, err)
	service.SetSubnetListUnavailable("owner", true)
	service.SetSubnetListUnavailable("other", true)
	beforeIDs := *generated

	service.Reset()

	for _, project := range []string{"owner", "other"} {
		page, err := service.GetSubnetListPage(project, app.SubnetListFilter{}, app.SubnetPageOptions{})
		require.NoError(t, err)
		assert.Empty(t, page.Items)
	}
	assert.Equal(t, beforeIDs, *generated)
}

func TestSubnetListUnavailableConcurrentRequestsConsumeExactlyOnce(t *testing.T) {
	service, _, _, _ := newSubnetListFaultFixture(t)
	baseline := service.ListSubnetsPage("owner", app.SubnetListFilter{}, app.SubnetPageOptions{})
	service.SetSubnetListUnavailable("owner", true)
	type result struct {
		page app.Page[domain.Subnet]
		err  error
	}
	results := make(chan result, 16)
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			page, err := service.GetSubnetListPage("owner", app.SubnetListFilter{}, app.SubnetPageOptions{})
			results <- result{page: page, err: err}
		})
	}
	workers.Wait()
	close(results)

	failed, succeeded := 0, 0
	for result := range results {
		if errors.Is(result.err, app.ErrSubnetListUnavailable) {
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
