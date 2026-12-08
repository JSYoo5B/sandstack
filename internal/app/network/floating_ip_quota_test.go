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

func newFloatingIPQuotaFixture(cidr string) (*app.Service, string, *int) {
	seed, external, subnet, _ := newExternalNetworkFixture(cidr)
	generated := 0
	service := app.NewWithExternalNetwork(seed, external, subnet, func() string {
		generated++
		return fixtureID(10000 + generated)
	})
	return service, external.ID, &generated
}

// Owned resource counts and -1 handling follow the native quota driver.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/quota/driver_nolock.py#L61-L98
func TestFloatingIPQuotaDefaultUnlimitedAndReset(t *testing.T) {
	service, externalID, generated := newFloatingIPQuotaFixture("203.0.113.0/24")
	request := app.FloatingIPCreate{NetworkID: externalID}
	for range 50 {
		created, err := service.CreateFloatingIP("owner", request)
		require.NoError(t, err)
		require.Equal(t, domain.FloatingIPStatusDown, created.Status)
	}
	beforeIDs := *generated
	_, err := service.CreateFloatingIP("owner", request)
	assert.ErrorIs(t, err, app.ErrFloatingIPOverQuota)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, 50, service.QuotaDetails("owner").Used.FloatingIP)
	assert.Zero(t, service.QuotaDetails("owner").Used.Port)

	limit := -1
	require.NoError(t, service.SetFloatingIPQuota("owner", &limit))
	limit = 0
	_, err = service.CreateFloatingIP("owner", request)
	require.NoError(t, err)
	assert.Equal(t, -1, service.Quota("owner").FloatingIP)
	require.NoError(t, service.SetFloatingIPQuota("other", &limit))

	service.Reset()

	assert.Equal(t, app.DefaultQuota(), service.Quota("owner"))
	assert.Equal(t, app.DefaultQuota(), service.Quota("other"))
	assert.Zero(t, service.QuotaDetails("owner").Used.FloatingIP)
	assert.Zero(t, service.QuotaDetails("").Used.Port)
}

func TestFloatingIPQuotaOwnershipDeletionAddressReuseAndClear(t *testing.T) {
	service, externalID, _ := newFloatingIPQuotaFixture("203.0.113.0/29")
	request := app.FloatingIPCreate{NetworkID: externalID}
	_, err := service.CreateFloatingIP("other", request)
	require.NoError(t, err)
	limit := 1
	require.NoError(t, service.SetFloatingIPQuota("owner", &limit))
	portLimit := 0
	require.NoError(t, service.SetPortQuota("owner", &portLimit))
	first, err := service.CreateFloatingIP("owner", request)
	require.NoError(t, err, "internal empty-owner ports bypass the public port quota")
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.FloatingIP)
	assert.Equal(t, 1, service.QuotaDetails("other").Used.FloatingIP)
	assert.Zero(t, service.QuotaDetails("owner").Used.Port)
	_, err = service.CreateFloatingIP("owner", request)
	assert.ErrorIs(t, err, app.ErrFloatingIPOverQuota)

	require.NoError(t, service.DeleteFloatingIP("owner", first.ID))
	replacement, err := service.CreateFloatingIP("owner", request)
	require.NoError(t, err)
	assert.Equal(t, first.FloatingAddress, replacement.FloatingAddress)
	assert.NotEqual(t, first.FloatingPortID, replacement.FloatingPortID)
	assert.Equal(t, 2, service.QuotaDetails("").Used.Port)
	limit = 0
	require.NoError(t, service.SetFloatingIPQuota("owner", &limit))
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.FloatingIP)
	_, err = service.CreateFloatingIP("owner", request)
	assert.ErrorIs(t, err, app.ErrFloatingIPOverQuota)
	require.NoError(t, service.SetFloatingIPQuota("owner", nil))
	_, err = service.CreateFloatingIP("owner", request)
	require.NoError(t, err)
	assert.Equal(t, 50, service.Quota("owner").FloatingIP)
}

// Quota enforcement precedes L3 allocation, association and backing-port work.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/hooks/quota_enforcement.py#L32-L76
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/l3_db.py#L1514-L1607
func TestFloatingIPQuotaRejectsBeforeLookupOrMutation(t *testing.T) {
	service, externalID, generated := newFloatingIPQuotaFixture("203.0.113.0/29")
	limit := 0
	require.NoError(t, service.SetFloatingIPQuota("owner", &limit))
	beforeNetwork, err := service.Get("owner", externalID)
	require.NoError(t, err)
	beforeIDs := *generated
	beforeUsage := service.QuotaDetails("owner").Used

	_, err = service.CreateFloatingIP("owner", app.FloatingIPCreate{NetworkID: fixtureID(999)})
	assert.ErrorIs(t, err, app.ErrFloatingIPOverQuota)
	_, err = service.CreateFloatingIP("owner", app.FloatingIPCreate{
		NetworkID: externalID, PortID: fixtureID(999),
	})
	assert.ErrorIs(t, err, app.ErrFloatingIPOverQuota)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, beforeUsage, service.QuotaDetails("owner").Used)
	assert.Zero(t, service.QuotaDetails("").Used.Port)
	afterNetwork, err := service.Get("owner", externalID)
	require.NoError(t, err)
	assert.Equal(t, beforeNetwork, afterNetwork)

	require.NoError(t, service.SetFloatingIPQuota("owner", nil))
	created, err := service.CreateFloatingIP("owner", app.FloatingIPCreate{NetworkID: externalID})
	require.NoError(t, err)
	assert.Equal(t, 0, created.RevisionNumber,
		"rejected requests did not allocate or revise floating-IP attributes")
}

func TestFloatingIPQuotaPoolFailureLeavesCapacityAndNoBackingPortLeak(t *testing.T) {
	service, externalID, generated := newFloatingIPQuotaFixture("203.0.113.0/30")
	limit := 2
	require.NoError(t, service.SetFloatingIPQuota("owner", &limit))
	request := app.FloatingIPCreate{NetworkID: externalID}
	first, err := service.CreateFloatingIP("owner", request)
	require.NoError(t, err)
	beforeIDs := *generated

	_, err = service.CreateFloatingIP("owner", request)
	assert.ErrorIs(t, err, app.ErrPortIPExhausted)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.FloatingIP)
	assert.Equal(t, 1, service.QuotaDetails("").Used.Port)
	assert.Zero(t, service.QuotaDetails("owner").Used.Port)

	require.NoError(t, service.DeleteFloatingIP("owner", first.ID))
	assert.Zero(t, service.QuotaDetails("").Used.Port)
	replacement, err := service.CreateFloatingIP("owner", request)
	require.NoError(t, err)
	assert.Equal(t, first.FloatingAddress, replacement.FloatingAddress)
	assert.Equal(t, 1, service.QuotaDetails("").Used.Port)
}

func TestFloatingIPQuotaInvalidOverridesPreservePreviousLimit(t *testing.T) {
	service, _, _ := newFloatingIPQuotaFixture("203.0.113.0/29")
	limit := 2
	require.NoError(t, service.SetFloatingIPQuota("owner", &limit))
	for _, invalid := range []int{-2, math.MaxInt32 + 1} {
		assert.ErrorIs(t, service.SetFloatingIPQuota("owner", &invalid), app.ErrInvalidFloatingIPQuota)
		assert.Equal(t, 2, service.Quota("owner").FloatingIP)
	}
	limit = math.MaxInt32
	require.NoError(t, service.SetFloatingIPQuota("owner", &limit))
	assert.Equal(t, math.MaxInt32, service.Quota("owner").FloatingIP)
}

func TestFloatingIPQuotaConcurrentCreatesAreAtomic(t *testing.T) {
	service, externalID, _ := newFloatingIPQuotaFixture("203.0.113.0/24")
	limit := 3
	require.NoError(t, service.SetFloatingIPQuota("owner", &limit))
	results := make(chan error, 16)
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			_, err := service.CreateFloatingIP("owner", app.FloatingIPCreate{NetworkID: externalID})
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
		case errors.Is(err, app.ErrFloatingIPOverQuota):
			rejected++
		default:
			t.Errorf("unexpected create error: %v", err)
		}
	}
	assert.Equal(t, 3, succeeded)
	assert.Equal(t, 13, rejected)
	assert.Equal(t, 3, service.QuotaDetails("owner").Used.FloatingIP)
	assert.Equal(t, 3, service.QuotaDetails("").Used.Port)
	assert.Zero(t, service.QuotaDetails("owner").Used.Port)
}
