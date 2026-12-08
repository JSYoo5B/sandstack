package network_test

import (
	"errors"
	"math"
	"sync"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The quota driver counts project-owned rows and bypasses the limit at -1.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/quota/driver_nolock.py#L61-L98
func TestRouterQuotaDefaultUnlimitedAndReset(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	for range 10 {
		_, err := service.CreateRouter("owner", "within-default", "", true)
		require.NoError(t, err)
	}
	beforeIDs := *generated
	_, err := service.CreateRouter("owner", "above-default", "", true)
	assert.ErrorIs(t, err, app.ErrRouterOverQuota)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, 10, service.QuotaDetails("owner").Used.Router)

	limit := -1
	require.NoError(t, service.SetRouterQuota("owner", &limit))
	limit = 0
	_, err = service.CreateRouter("owner", "unlimited", "", true)
	require.NoError(t, err)
	assert.Equal(t, -1, service.Quota("owner").Router)
	require.NoError(t, service.SetRouterQuota("other", &limit))

	service.Reset()

	assert.Equal(t, app.DefaultQuota(), service.Quota("owner"))
	assert.Equal(t, app.DefaultQuota(), service.Quota("other"))
	assert.Zero(t, service.QuotaDetails("owner").Used.Router)
	assert.Empty(t, service.ListRouters("owner", app.RouterListFilter{}))
}

func TestRouterQuotaOwnershipDeletionAndClear(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	_, err := service.CreateRouter("other", "foreign", "", true)
	require.NoError(t, err)
	limit := 1
	require.NoError(t, service.SetRouterQuota("owner", &limit))
	owned, err := service.CreateRouter("owner", "owned", "", true)
	require.NoError(t, err)
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.Router)
	assert.Equal(t, 1, service.QuotaDetails("other").Used.Router)
	_, err = service.CreateRouter("owner", "at-cap", "", true)
	assert.ErrorIs(t, err, app.ErrRouterOverQuota)

	require.NoError(t, service.DeleteRouter("owner", owned.ID))
	_, err = service.CreateRouter("owner", "recovered", "", true)
	require.NoError(t, err)
	limit = 0
	require.NoError(t, service.SetRouterQuota("owner", &limit))
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.Router)
	_, err = service.CreateRouter("owner", "lowered", "", true)
	assert.ErrorIs(t, err, app.ErrRouterOverQuota)
	require.NoError(t, service.SetRouterQuota("owner", nil))
	_, err = service.CreateRouter("owner", "cleared", "", true)
	require.NoError(t, err)
	assert.Equal(t, 10, service.Quota("owner").Router)
}

// The default Pecan quota hook precedes plugin AZ callbacks and gateway work.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/app.py#L27-L45
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/availability_zone/router.py#L43-L66
func TestRouterQuotaPrecedesAZAndGatewayWithoutMutation(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	limit := 0
	require.NoError(t, service.SetRouterQuota("owner", &limit))
	beforeUsage := service.QuotaDetails("owner").Used
	beforeNetwork, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	beforeIDs := *generated
	missingGateway := app.RouterGatewayUpdate{NetworkID: fixtureID(999)}

	_, err = service.CreateRouterWithHints("owner", "at-cap", "", true,
		app.RouterGatewayUpdate{}, []string{"unknown"})
	assert.ErrorIs(t, err, app.ErrRouterOverQuota)
	_, err = service.CreateRouterWithGateway("owner", "at-cap", "", true, missingGateway)
	assert.ErrorIs(t, err, app.ErrRouterOverQuota)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, beforeUsage, service.QuotaDetails("owner").Used)
	afterNetwork, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Equal(t, beforeNetwork, afterNetwork)

	require.NoError(t, service.SetRouterQuota("owner", nil))
	_, err = service.CreateRouterWithHints("owner", "unknown-az", "", true,
		app.RouterGatewayUpdate{}, []string{"unknown"})
	assert.ErrorIs(t, err, app.ErrAvailabilityZoneNotFound)
	assert.Equal(t, beforeIDs, *generated)
	_, err = service.CreateRouterWithGateway("owner", "missing-gateway", "", true, missingGateway)
	assert.ErrorIs(t, err, app.ErrNetworkNotFound)
	assert.Zero(t, service.QuotaDetails("owner").Used.Router)
}

func TestRouterQuotaGatewayFailureDoesNotConsumeCapacity(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/30")
	limit := 2
	require.NoError(t, service.SetRouterQuota(seed.ProjectID, &limit))
	gateway := app.RouterGatewayUpdate{NetworkID: external.ID}
	first, err := service.CreateRouterWithGateway(seed.ProjectID, "first", "", true, gateway)
	require.NoError(t, err)
	require.NotNil(t, first.Gateway)

	_, err = service.CreateRouterWithGateway(seed.ProjectID, "ipam-fails", "", true, gateway)
	assert.ErrorIs(t, err, app.ErrPortIPExhausted)
	assert.Equal(t, 1, service.QuotaDetails(seed.ProjectID).Used.Router)
	assert.Equal(t, 1, service.QuotaDetails("").Used.Port)
	stillFirst, err := service.GetRouter(seed.ProjectID, first.ID)
	require.NoError(t, err)
	assert.Equal(t, first, stillFirst)

	_, err = service.CreateRouter(seed.ProjectID, "gateway-free-retry", "", true)
	require.NoError(t, err)
	assert.Equal(t, 2, service.QuotaDetails(seed.ProjectID).Used.Router)
}

func TestRouterQuotaInvalidOverridePreservesPreviousLimit(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 2
	require.NoError(t, service.SetRouterQuota("owner", &limit))
	for _, invalid := range []int{-2, math.MaxInt32 + 1} {
		assert.ErrorIs(t, service.SetRouterQuota("owner", &invalid), app.ErrInvalidRouterQuota)
		assert.Equal(t, 2, service.Quota("owner").Router)
	}
	limit = math.MaxInt32
	require.NoError(t, service.SetRouterQuota("owner", &limit))
	assert.Equal(t, math.MaxInt32, service.Quota("owner").Router)
}

func TestRouterQuotaConcurrentCreatesAreAtomic(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 3
	require.NoError(t, service.SetRouterQuota("owner", &limit))
	results := make(chan error, 16)
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			_, err := service.CreateRouter("owner", "concurrent", "", true)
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
		case errors.Is(err, app.ErrRouterOverQuota):
			rejected++
		default:
			t.Errorf("unexpected create error: %v", err)
		}
	}
	assert.Equal(t, 3, succeeded)
	assert.Equal(t, 13, rejected)
	assert.Equal(t, 3, service.QuotaDetails("owner").Used.Router)
}
