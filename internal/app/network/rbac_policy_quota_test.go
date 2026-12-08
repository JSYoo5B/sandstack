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

// The default quota driver counts rows owned by the requesting project.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/quota/driver_nolock.py#L61-L98
func TestRBACPolicyQuotaDefaultUnlimitedAndReset(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	for index := range 10 {
		_, err := service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), fixtureID(3000+index)))
		require.NoError(t, err)
	}
	beforeIDs := *generated
	_, err := service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), fixtureID(4000)))
	assert.ErrorIs(t, err, app.ErrRBACPolicyOverQuota)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, 10, service.QuotaDetails("owner").Used.RBACPolicy)

	limit := -1
	require.NoError(t, service.SetRBACPolicyQuota("owner", &limit))
	limit = 0
	_, err = service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), fixtureID(4000)))
	require.NoError(t, err)
	assert.Equal(t, -1, service.Quota("owner").RBACPolicy)
	require.NoError(t, service.SetRBACPolicyQuota("other", &limit))

	service.Reset()

	assert.Equal(t, app.DefaultQuota(), service.Quota("owner"))
	assert.Equal(t, app.DefaultQuota(), service.Quota("other"))
	assert.Zero(t, service.QuotaDetails("owner").Used.RBACPolicy)
	assert.False(t, service.NetworkShared(fixtureID(3000), fixtureID(1000)))
}

func TestRBACPolicyQuotaPreservesVisibilityAndRevisionThenRecovers(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	limit := 1
	require.NoError(t, service.SetRBACPolicyQuota("owner", &limit))
	targetA, targetB := fixtureID(3000), fixtureID(3001)
	first, err := service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), targetA))
	require.NoError(t, err)
	before, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	beforeIDs := *generated

	_, err = service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), targetB))
	assert.ErrorIs(t, err, app.ErrRBACPolicyOverQuota)
	assert.True(t, service.NetworkShared(targetA, fixtureID(1000)))
	assert.False(t, service.NetworkShared(targetB, fixtureID(1000)))
	after, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Equal(t, before, after)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.RBACPolicy)

	require.NoError(t, service.DeleteRBACPolicy("owner", first.ID))
	_, err = service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), targetB))
	require.NoError(t, err)
	assert.False(t, service.NetworkShared(targetA, fixtureID(1000)))
	assert.True(t, service.NetworkShared(targetB, fixtureID(1000)))
}

func TestRBACPolicyQuotaOwnershipUpdatesAndNetworkCascade(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	foreign, err := service.Create("other", "foreign", false)
	require.NoError(t, err)
	_, err = service.CreateRBACPolicy("other", shareRequest(foreign.ID, fixtureID(3000)))
	require.NoError(t, err)
	owned, err := service.Create("owner", "disposable", false)
	require.NoError(t, err)
	limit := 1
	require.NoError(t, service.SetRBACPolicyQuota("owner", &limit))
	policy, err := service.CreateRBACPolicy("owner", shareRequest(owned.ID, fixtureID(3000)))
	require.NoError(t, err)
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.RBACPolicy)
	assert.Equal(t, 1, service.QuotaDetails("other").Used.RBACPolicy)

	limit = 0
	require.NoError(t, service.SetRBACPolicyQuota("owner", &limit))
	updated, err := service.UpdateRBACPolicyTarget("owner", policy.ID, fixtureID(3001))
	require.NoError(t, err, "target updates consume no new quota row")
	assert.Equal(t, fixtureID(3001), updated.TargetProject)
	assert.False(t, service.NetworkShared(fixtureID(3000), owned.ID))
	assert.True(t, service.NetworkShared(fixtureID(3001), owned.ID))
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.RBACPolicy)

	require.NoError(t, service.Delete("owner", owned.ID))
	assert.Zero(t, service.QuotaDetails("owner").Used.RBACPolicy)
	limit = 1
	require.NoError(t, service.SetRBACPolicyQuota("owner", &limit))
	_, err = service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), fixtureID(3000)))
	require.NoError(t, err, "network deletion frees the cascaded policy's quota slot")
	require.NoError(t, service.SetRBACPolicyQuota("owner", nil))
	_, err = service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), fixtureID(3001)))
	require.NoError(t, err)
}

func TestRBACPolicyQuotaValidationAndBusinessErrorOrder(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	limit := 0
	require.NoError(t, service.SetRBACPolicyQuota("owner", &limit))
	request := shareRequest(fixtureID(999), fixtureID(3000))
	_, err := service.CreateRBACPolicy("owner", request)
	assert.ErrorIs(t, err, app.ErrRBACPolicyOverQuota)
	request.ObjectType = "unsupported"
	_, err = service.CreateRBACPolicy("owner", request)
	assert.ErrorIs(t, err, app.ErrRBACObjectTypeUnknown)
	request = shareRequest(fixtureID(1000), "")
	_, err = service.CreateRBACPolicy("owner", request)
	assert.ErrorIs(t, err, app.ErrRBACPolicyTargetRequired)
	assert.Zero(t, *generated)

	limit = 2
	require.NoError(t, service.SetRBACPolicyQuota("owner", &limit))
	valid := shareRequest(fixtureID(1000), fixtureID(3000))
	_, err = service.CreateRBACPolicy("owner", valid)
	require.NoError(t, err)
	beforeIDs := *generated
	_, err = service.CreateRBACPolicy("owner", valid)
	assert.ErrorIs(t, err, app.ErrRBACPolicyDuplicate)
	invalid := shareRequest(fixtureID(1000), fixtureID(3001))
	invalid.Action = "invalid"
	_, err = service.CreateRBACPolicy("owner", invalid)
	assert.ErrorIs(t, err, app.ErrRBACInvalidAction)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.RBACPolicy)
	_, err = service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), fixtureID(3001)))
	require.NoError(t, err)
	_, err = service.CreateRBACPolicy("owner", valid)
	assert.ErrorIs(t, err, app.ErrRBACPolicyOverQuota,
		"at the cap quota enforcement precedes duplicate detection")
}

func TestRBACPolicyQuotaInvalidOverridesPreservePreviousLimit(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 2
	require.NoError(t, service.SetRBACPolicyQuota("owner", &limit))
	for _, invalid := range []int{-2, math.MaxInt32 + 1} {
		assert.ErrorIs(t, service.SetRBACPolicyQuota("owner", &invalid), app.ErrInvalidRBACPolicyQuota)
		assert.Equal(t, 2, service.Quota("owner").RBACPolicy)
	}
	limit = math.MaxInt32
	require.NoError(t, service.SetRBACPolicyQuota("owner", &limit))
	assert.Equal(t, math.MaxInt32, service.Quota("owner").RBACPolicy)
}

func TestRBACPolicyQuotaConcurrentCreatesAreAtomic(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 3
	require.NoError(t, service.SetRBACPolicyQuota("owner", &limit))
	results := make(chan error, 16)
	var workers sync.WaitGroup
	for index := range 16 {
		workers.Go(func() {
			_, err := service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), fixtureID(3000+index)))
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
		case errors.Is(err, app.ErrRBACPolicyOverQuota):
			rejected++
		default:
			t.Errorf("unexpected create error: %v", err)
		}
	}
	assert.Equal(t, 3, succeeded)
	assert.Equal(t, 13, rejected)
	assert.Equal(t, 3, service.QuotaDetails("owner").Used.RBACPolicy)
}
