package network_test

import (
	"errors"
	"math"
	"sync"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newNetworkQuotaFixture() (*app.Service, *int) {
	generated := 0
	service := app.NewWithExternalNetwork(
		domain.Network{ID: fixtureID(1000), Name: "seed", ProjectID: "owner"},
		domain.Network{ID: fixtureID(2000), Name: "external", ProjectID: "admin"},
		domain.Subnet{},
		func() string { generated++; return fixtureID(10000 + generated) },
	)
	return service, &generated
}

// The native no-lock driver rejects used+requested above the limit; unlimited
// bypasses that check. SandStack serializes its check and insertion itself.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/quota/driver_nolock.py#L61-L83
func TestNetworkQuotaEnforcesDefaultAndUnlimitedThenResetRestoresSeed(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	for range 99 {
		_, err := service.Create("owner", "within-default", false)
		require.NoError(t, err)
	}
	require.Equal(t, 100, service.QuotaDetails("owner").Used.Network)
	before := *generated
	_, err := service.Create("owner", "above-default", false)
	assert.ErrorIs(t, err, app.ErrNetworkOverQuota)
	assert.Equal(t, before, *generated)
	assert.Equal(t, 100, service.Quota("owner").Network)

	unlimited := -1
	require.NoError(t, service.SetNetworkQuota("owner", &unlimited))
	unlimited = 0
	_, err = service.Create("owner", "beyond-default", false)
	require.NoError(t, err)
	assert.Equal(t, -1, service.Quota("owner").Network, "the setter stores a value, not the caller's pointer")
	assert.Equal(t, 101, service.QuotaDetails("owner").Used.Network)
	require.NoError(t, service.SetNetworkQuota("other", &unlimited))

	service.Reset()

	assert.Equal(t, app.DefaultQuota(), service.Quota("owner"))
	assert.Equal(t, app.DefaultQuota(), service.Quota("other"))
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.Network)
	assert.Equal(t, 1, service.QuotaDetails("admin").Used.Network)
	assert.Zero(t, service.QuotaDetails("other").Used.Network)
}

func TestNetworkQuotaCountsOwnersAndRecoversAfterDeletionAndClear(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 2
	require.NoError(t, service.SetNetworkQuota("owner", &limit))
	created, err := service.Create("owner", "second", false)
	require.NoError(t, err)
	foreign, err := service.Create("other", "unrelated-owner", false)
	require.NoError(t, err)
	_, err = service.CreateRBACPolicy("other", shareRequest(foreign.ID, "owner"))
	require.NoError(t, err)
	_, err = service.Get("owner", foreign.ID)
	require.NoError(t, err, "the other project's network is visible through its sharing policy")
	details := service.QuotaDetails("owner")
	assert.Equal(t, 2, details.Limit.Network)
	assert.Equal(t, 2, details.Used.Network, "visible external and foreign networks do not count")
	_, err = service.Create("owner", "at-cap", false)
	assert.ErrorIs(t, err, app.ErrNetworkOverQuota)

	require.NoError(t, service.Delete("owner", created.ID))
	replacement, err := service.Create("owner", "recovered-slot", false)
	require.NoError(t, err)
	limit = 0
	require.NoError(t, service.SetNetworkQuota("owner", &limit))
	preserved, err := service.Get("owner", replacement.ID)
	require.NoError(t, err)
	assert.Equal(t, replacement, preserved, "lowering below usage does not alter existing resources")
	_, err = service.Create("owner", "below-current-usage", false)
	assert.ErrorIs(t, err, app.ErrNetworkOverQuota)
	assert.Equal(t, 2, service.QuotaDetails("owner").Used.Network)

	require.NoError(t, service.SetNetworkQuota("owner", nil))
	_, err = service.Create("owner", "recovered-default", false)
	require.NoError(t, err)
	assert.Equal(t, 100, service.Quota("owner").Network)
	assert.Equal(t, 3, service.QuotaDetails("owner").Used.Network)
	assert.Equal(t, 1, service.QuotaDetails("other").Used.Network)
}

func TestNetworkQuotaFailurePrecedesDefaultGroupIDsAndAZBusinessValidation(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	limit := 0
	require.NoError(t, service.SetNetworkQuota("fresh", &limit))
	before := *generated
	_, err := service.CreateNetworkWithRequest("fresh", app.NetworkCreate{
		Name: "blocked", AvailabilityZoneHints: []string{"missing-zone"},
	})
	assert.ErrorIs(t, err, app.ErrNetworkOverQuota)
	assert.Equal(t, before, *generated)
	assert.Equal(t, app.QuotaSet{}, service.QuotaDetails("fresh").Used,
		"a quota failure cannot create the default security group or its rules")
	_, err = service.Create("fresh", "blocked-valid-request", false)
	assert.ErrorIs(t, err, app.ErrNetworkOverQuota)
	assert.Equal(t, before, *generated)
	assert.Equal(t, app.QuotaSet{}, service.QuotaDetails("fresh").Used)
	require.NoError(t, service.SetNetworkQuota("fresh", nil))
	_, err = service.CreateNetworkWithRequest("fresh", app.NetworkCreate{
		Name: "invalid-zone", AvailabilityZoneHints: []string{"missing-zone"},
	})
	assert.ErrorIs(t, err, app.ErrAvailabilityZoneNotFound)
	assert.Equal(t, before, *generated)
	assert.Equal(t, app.QuotaSet{}, service.QuotaDetails("fresh").Used)
}

func TestNetworkQuotaRejectsInvalidOverridesWithoutChangingLimit(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 2
	require.NoError(t, service.SetNetworkQuota("owner", &limit))
	tooLarge := int64(math.MaxInt32) + 1
	for _, invalid := range []int{-2, int(tooLarge)} {
		err := service.SetNetworkQuota("owner", &invalid)
		assert.ErrorIs(t, err, app.ErrInvalidNetworkQuota)
		assert.Equal(t, 2, service.Quota("owner").Network)
	}
	maximum := int(math.MaxInt32)
	require.NoError(t, service.SetNetworkQuota("owner", &maximum))
	assert.Equal(t, maximum, service.Quota("owner").Network)
}

func TestNetworkQuotaConcurrentCreationsCannotOversubscribe(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 3
	require.NoError(t, service.SetNetworkQuota("fresh", &limit))
	const requests = 16
	results := make(chan error, requests)
	var group sync.WaitGroup
	for range requests {
		group.Go(func() {
			_, err := service.Create("fresh", "concurrent", false)
			results <- err
		})
	}
	group.Wait()
	close(results)
	successes, overQuota := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, app.ErrNetworkOverQuota):
			overQuota++
		default:
			require.NoError(t, err)
		}
	}
	assert.Equal(t, limit, successes)
	assert.Equal(t, requests-limit, overQuota)
	details := service.QuotaDetails("fresh")
	assert.Equal(t, limit, details.Limit.Network)
	assert.Equal(t, limit, details.Used.Network)
	assert.Equal(t, 1, details.Used.SecurityGroup)
	assert.Equal(t, 4, details.Used.SecurityGroupRule)
}
