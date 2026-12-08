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

// Default groups count as owned rows; public creation checks used+1 first.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/quota/driver_nolock.py#L61-L98
func TestSecurityGroupQuotaDefaultUnlimitedAndReset(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	for range 9 {
		_, err := service.CreateSecurityGroup("owner", "custom", "", true)
		require.NoError(t, err)
	}
	assert.Equal(t, 10, service.QuotaDetails("owner").Used.SecurityGroup)
	beforeIDs := *generated
	_, err := service.CreateSecurityGroup("owner", "above-default", "", true)
	assert.ErrorIs(t, err, app.ErrSecurityGroupOverQuota)
	assert.Equal(t, beforeIDs, *generated)

	limit := -1
	require.NoError(t, service.SetSecurityGroupQuota("owner", &limit))
	limit = 0
	_, err = service.CreateSecurityGroup("owner", "unlimited", "", true)
	require.NoError(t, err)
	assert.Equal(t, -1, service.Quota("owner").SecurityGroup)
	require.NoError(t, service.SetSecurityGroupQuota("other", &limit))

	service.Reset()

	assert.Equal(t, app.DefaultQuota(), service.Quota("owner"))
	assert.Equal(t, app.DefaultQuota(), service.Quota("other"))
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.SecurityGroup)
	assert.Equal(t, 4, service.QuotaDetails("owner").Used.SecurityGroupRule)
	assert.Zero(t, service.QuotaDetails("other").Used.SecurityGroup)
}

// Implicit default creation is below Pecan's public quota reservation. A fresh
// explicit create can therefore add both a default group and the requested one.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/securitygroups_db.py#L88-L136
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/securitygroups_db.py#L1169-L1205
func TestSecurityGroupQuotaFreshProjectImplicitDefaultAndReadBehavior(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	limit := 1
	require.NoError(t, service.SetSecurityGroupQuota("fresh", &limit))
	assert.Zero(t, service.QuotaDetails("fresh").Used.SecurityGroup)
	created, err := service.CreateSecurityGroup("fresh", "custom", "", true)
	require.NoError(t, err)
	assert.Equal(t, 2, service.QuotaDetails("fresh").Used.SecurityGroup)
	assert.Equal(t, 6, service.QuotaDetails("fresh").Used.SecurityGroupRule)
	_, err = service.CreateSecurityGroup("fresh", "second", "", true)
	assert.ErrorIs(t, err, app.ErrSecurityGroupOverQuota)
	require.NoError(t, service.DeleteSecurityGroup("fresh", created.ID))
	_, err = service.CreateSecurityGroup("fresh", "default-still-counts", "", true)
	assert.ErrorIs(t, err, app.ErrSecurityGroupOverQuota)

	limit = 0
	require.NoError(t, service.SetSecurityGroupQuota("empty", &limit))
	beforeIDs := *generated
	_, err = service.GetSecurityGroup("empty", "missing")
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
	assert.Equal(t, 0, service.Quota("empty").SecurityGroup)
	assert.Zero(t, service.QuotaDetails("empty").Used.SecurityGroup)
	_, err = service.CreateSecurityGroup("empty", "blocked", "", true)
	assert.ErrorIs(t, err, app.ErrSecurityGroupOverQuota)
	assert.Equal(t, beforeIDs, *generated)
	assert.Zero(t, service.QuotaDetails("empty").Used.SecurityGroupRule)

	listed := listSecurityGroups(t, service, "empty", app.SecurityGroupFilter{})
	require.Len(t, listed, 1)
	assert.Equal(t, "default", listed[0].Name)
	assert.Equal(t, 1, service.QuotaDetails("empty").Used.SecurityGroup)
	assert.Equal(t, 4, service.QuotaDetails("empty").Used.SecurityGroupRule)
}

func TestSecurityGroupQuotaOwnershipDeletionClearAndReservedName(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	_, err := service.CreateSecurityGroup("other", "foreign", "", true)
	require.NoError(t, err)
	limit := 2
	require.NoError(t, service.SetSecurityGroupQuota("owner", &limit))
	owned, err := service.CreateSecurityGroup("owner", "owned", "", true)
	require.NoError(t, err)
	assert.Equal(t, 2, service.QuotaDetails("owner").Used.SecurityGroup)
	assert.Equal(t, 2, service.QuotaDetails("other").Used.SecurityGroup)
	_, err = service.CreateSecurityGroup("owner", "at-cap", "", true)
	assert.ErrorIs(t, err, app.ErrSecurityGroupOverQuota)
	require.NoError(t, service.DeleteSecurityGroup("owner", owned.ID))
	_, err = service.CreateSecurityGroup("owner", "recovered", "", true)
	require.NoError(t, err)

	limit = 0
	require.NoError(t, service.SetSecurityGroupQuota("owner", &limit))
	beforeIDs := *generated
	_, err = service.CreateSecurityGroup("owner", "DEFAULT", "", true)
	assert.ErrorIs(t, err, app.ErrSecurityGroupDefaultName,
		"reserved-name body validation remains before public quota enforcement")
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, 2, service.QuotaDetails("owner").Used.SecurityGroup)
	_, err = service.CreateSecurityGroup("owner", "lowered", "", true)
	assert.ErrorIs(t, err, app.ErrSecurityGroupOverQuota)
	require.NoError(t, service.SetSecurityGroupQuota("owner", nil))
	_, err = service.CreateSecurityGroup("owner", "cleared", "", true)
	require.NoError(t, err)
}

func TestSecurityGroupQuotaInvalidOverridesPreservePreviousLimit(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 2
	require.NoError(t, service.SetSecurityGroupQuota("owner", &limit))
	for _, invalid := range []int{-2, math.MaxInt32 + 1} {
		assert.ErrorIs(t, service.SetSecurityGroupQuota("owner", &invalid), app.ErrInvalidSecurityGroupQuota)
		assert.Equal(t, 2, service.Quota("owner").SecurityGroup)
	}
	limit = math.MaxInt32
	require.NoError(t, service.SetSecurityGroupQuota("owner", &limit))
	assert.Equal(t, math.MaxInt32, service.Quota("owner").SecurityGroup)
}

func TestSecurityGroupQuotaConcurrentPublicCreatesAreAtomic(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 3
	require.NoError(t, service.SetSecurityGroupQuota("owner", &limit))
	results := make(chan error, 16)
	var workers sync.WaitGroup
	for range 16 {
		workers.Go(func() {
			_, err := service.CreateSecurityGroup("owner", "concurrent", "", true)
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
		case errors.Is(err, app.ErrSecurityGroupOverQuota):
			rejected++
		default:
			t.Errorf("unexpected create error: %v", err)
		}
	}
	assert.Equal(t, 2, succeeded, "the seeded default group already uses one slot")
	assert.Equal(t, 14, rejected)
	assert.Equal(t, 3, service.QuotaDetails("owner").Used.SecurityGroup)
	assert.Equal(t, 8, service.QuotaDetails("owner").Used.SecurityGroupRule)
}
