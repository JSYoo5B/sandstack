package network_test

import (
	"errors"
	"math"
	"net/netip"
	"sync"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Native quota reservations compare owned usage plus requested ports with the
// effective limit. These addressless ports isolate the default from IPAM.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/quota/driver_nolock.py#L61-L98
func TestPortQuotaDefaultUnlimitedAndReset(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	for range 500 {
		port, err := service.CreatePort("owner", fixtureID(1000), "addressless", false, nil)
		require.NoError(t, err)
		require.False(t, port.FixedIP.IsValid())
	}
	beforeIDs := *generated
	_, err := service.CreatePort("owner", fixtureID(1000), "above-default", false, nil)
	assert.ErrorIs(t, err, app.ErrPortOverQuota)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, 500, service.QuotaDetails("owner").Used.Port)

	limit := -1
	require.NoError(t, service.SetPortQuota("owner", &limit))
	limit = 0
	_, err = service.CreatePort("owner", fixtureID(1000), "unlimited", false, nil)
	require.NoError(t, err)
	assert.Equal(t, -1, service.Quota("owner").Port)
	require.NoError(t, service.SetPortQuota("other", &limit))

	service.Reset()

	assert.Equal(t, app.DefaultQuota(), service.Quota("owner"))
	assert.Equal(t, app.DefaultQuota(), service.Quota("other"))
	assert.Zero(t, service.QuotaDetails("owner").Used.Port)
	assert.Empty(t, service.ListPorts("owner", app.PortListFilter{}))
}

func TestPortQuotaCountsOwnersOnSharedNetworksAndRecovers(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	_, err := service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), "other"))
	require.NoError(t, err)
	foreign, err := service.CreatePort("other", fixtureID(1000), "foreign", false, nil)
	require.NoError(t, err)
	assert.Equal(t, "other", foreign.ProjectID)

	limit := 1
	require.NoError(t, service.SetPortQuota("owner", &limit))
	owned, err := service.CreatePort("owner", fixtureID(1000), "owned", false, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.Port)
	assert.Equal(t, 1, service.QuotaDetails("other").Used.Port)
	_, err = service.CreatePort("owner", fixtureID(1000), "at-cap", false, nil)
	assert.ErrorIs(t, err, app.ErrPortOverQuota)

	require.NoError(t, service.DeletePort("owner", owned.ID))
	_, err = service.CreatePort("owner", fixtureID(1000), "recovered", false, nil)
	require.NoError(t, err)
	limit = 0
	require.NoError(t, service.SetPortQuota("owner", &limit))
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.Port)
	_, err = service.CreatePort("owner", fixtureID(1000), "lowered", false, nil)
	assert.ErrorIs(t, err, app.ErrPortOverQuota)
	require.NoError(t, service.SetPortQuota("owner", nil))
	_, err = service.CreatePort("owner", fixtureID(1000), "cleared", false, nil)
	require.NoError(t, err)
	assert.Equal(t, 500, service.Quota("owner").Port)
}

// Body validation precedes the quota hook, which precedes plugin operations.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/app.py#L27-L45
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/hooks/quota_enforcement.py#L32-L76
func TestPortQuotaRejectsBeforeLookupSecurityAndAllocation(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	limit := 0
	require.NoError(t, service.SetPortQuota("owner", &limit))
	require.NoError(t, service.SetPortQuota("fresh", &limit))
	before, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	beforeUsage := service.QuotaDetails("owner").Used
	beforeIDs := *generated

	_, err = service.CreatePort("fresh", fixtureID(999), "no-parent", false, nil)
	assert.ErrorIs(t, err, app.ErrPortOverQuota)
	groups := []string{fixtureID(999)}
	_, err = service.CreatePortWithRequest("owner", fixtureID(1000), app.PortCreate{
		SecurityGroups: &groups,
	})
	assert.ErrorIs(t, err, app.ErrPortOverQuota)
	after, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Equal(t, before, after)
	assert.Equal(t, beforeUsage, service.QuotaDetails("owner").Used)
	assert.Zero(t, service.QuotaDetails("fresh").Used.SecurityGroup)
	assert.Equal(t, beforeIDs, *generated)

	require.NoError(t, service.SetPortQuota("fresh", nil))
	_, err = service.CreatePort("fresh", fixtureID(999), "no-parent", false, nil)
	assert.ErrorIs(t, err, app.ErrNetworkNotFound)
}

func TestPortQuotaIPAMFailureDoesNotConsumeCapacity(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	_, err := service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.42.0.0/30"),
	})
	require.NoError(t, err)
	limit := 2
	require.NoError(t, service.SetPortQuota("owner", &limit))
	first, err := service.CreatePort("owner", fixtureID(1000), "only-address", false, nil)
	require.NoError(t, err)
	beforeIDs := *generated

	_, err = service.CreatePort("owner", fixtureID(1000), "exhausted", false, nil)
	assert.ErrorIs(t, err, app.ErrPortIPExhausted)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.Port)
	require.NoError(t, service.DeletePort("owner", first.ID))
	_, err = service.CreatePort("owner", fixtureID(1000), "retry", false, nil)
	require.NoError(t, err)
}

func TestPortQuotaInvalidOverridesRetainPreviousLimit(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 2
	require.NoError(t, service.SetPortQuota("owner", &limit))
	for _, invalid := range []int{-2, math.MaxInt32 + 1} {
		assert.ErrorIs(t, service.SetPortQuota("owner", &invalid), app.ErrInvalidPortQuota)
		assert.Equal(t, 2, service.Quota("owner").Port)
	}
	limit = math.MaxInt32
	require.NoError(t, service.SetPortQuota("owner", &limit))
	assert.Equal(t, math.MaxInt32, service.Quota("owner").Port)
}

func TestPortQuotaConcurrentPublicCreatesAreAtomic(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 3
	require.NoError(t, service.SetPortQuota("owner", &limit))
	results := make(chan error, 16)
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			_, err := service.CreatePort("owner", fixtureID(1000), "concurrent", false, nil)
			results <- err
		})
	}
	workers.Wait()
	close(results)

	succeeded, rejected := 0, 0
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, app.ErrPortOverQuota):
			rejected++
		default:
			t.Errorf("unexpected create error: %v", err)
		}
	}
	assert.Equal(t, 3, succeeded)
	assert.Equal(t, 13, rejected)
	assert.Equal(t, 3, service.QuotaDetails("owner").Used.Port)
}

// Native L3 creates directly through the core plugin, bypassing Pecan quota.
// Router interfaces have the router's owner; gateways have an empty owner.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/l3_db.py#L959-L967
func TestPortQuotaInternalRouterPortsBypassPublicGuardButCountByOwner(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/29")
	subnet, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.42.0.0/24"),
	})
	require.NoError(t, err)
	router, err := service.CreateRouter(seed.ProjectID, "router", "", true)
	require.NoError(t, err)
	limit := 0
	require.NoError(t, service.SetPortQuota(seed.ProjectID, &limit))

	managed, err := service.AddRouterInterface(seed.ProjectID, router.ID, subnet.ID)
	require.NoError(t, err)
	assert.Equal(t, seed.ProjectID, managed.ProjectID)
	assert.Equal(t, 1, service.QuotaDetails(seed.ProjectID).Used.Port)
	_, err = service.UpdateRouter(seed.ProjectID, router.ID, app.RouterUpdate{
		Gateway: &app.RouterGatewayUpdate{NetworkID: external.ID},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, service.QuotaDetails(seed.ProjectID).Used.Port,
		"the empty-owner gateway is excluded from project usage")
	assert.Equal(t, 1, service.QuotaDetails("").Used.Port)

	limit = 1
	require.NoError(t, service.SetPortQuota(seed.ProjectID, &limit))
	_, err = service.CreatePort(seed.ProjectID, seed.ID, "interface-counts", false, nil)
	assert.ErrorIs(t, err, app.ErrPortOverQuota)
	_, err = service.RemoveRouterInterface(seed.ProjectID, router.ID, subnet.ID)
	require.NoError(t, err)
	_, err = service.CreatePort(seed.ProjectID, seed.ID, "released-interface", false, nil)
	require.NoError(t, err)
}
