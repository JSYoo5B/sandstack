package network_test

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"sync"
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func quotaSubnet(index int) app.SubnetCreate {
	return app.SubnetCreate{CIDR: netip.MustParsePrefix(fmt.Sprintf("10.42.%d.0/24", index))}
}

// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/conf/quota.py#L50-L64
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/db/quota/driver_nolock.py#L61-L83
func TestSubnetQuotaDefaultUnlimitedAndReset(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	for index := range 100 {
		_, err := service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(index))
		require.NoError(t, err)
	}
	before := *generated
	_, err := service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(100))
	assert.ErrorIs(t, err, app.ErrSubnetOverQuota)
	assert.Equal(t, before, *generated)
	assert.Equal(t, 100, service.QuotaDetails("owner").Used.Subnet)

	unlimited := -1
	require.NoError(t, service.SetSubnetQuota("owner", &unlimited))
	unlimited = 0
	_, err = service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(100))
	require.NoError(t, err)
	assert.Equal(t, -1, service.Quota("owner").Subnet)
	require.NoError(t, service.SetSubnetQuota("other", &unlimited))
	service.Reset()

	assert.Equal(t, app.DefaultQuota(), service.Quota("owner"))
	assert.Equal(t, app.DefaultQuota(), service.Quota("other"))
	assert.Zero(t, service.QuotaDetails("owner").Used.Subnet)
}

func TestSubnetQuotaCountsOwnersAndRecoversAfterDeleteAndClear(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	foreign, err := service.Create("other", "shared", false)
	require.NoError(t, err)
	foreignSubnet, err := service.CreateSubnet("other", foreign.ID, quotaSubnet(1))
	require.NoError(t, err)
	_, err = service.CreateRBACPolicy("other", shareRequest(foreign.ID, "owner"))
	require.NoError(t, err)
	_, err = service.GetSubnet("owner", foreignSubnet.ID)
	require.NoError(t, err)
	externalSubnet, err := service.CreateSubnet("admin", fixtureID(2000), quotaSubnet(2))
	require.NoError(t, err)
	_, err = service.GetSubnet("owner", externalSubnet.ID)
	require.NoError(t, err)

	limit := 1
	require.NoError(t, service.SetSubnetQuota("owner", &limit))
	owned, err := service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(3))
	require.NoError(t, err)
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.Subnet,
		"visible shared and external subnets belong to other projects")
	_, err = service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(4))
	assert.ErrorIs(t, err, app.ErrSubnetOverQuota)

	require.NoError(t, service.DeleteSubnet("owner", owned.ID))
	_, err = service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(4))
	require.NoError(t, err)
	limit = 0
	require.NoError(t, service.SetSubnetQuota("owner", &limit))
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.Subnet)
	_, err = service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(5))
	assert.ErrorIs(t, err, app.ErrSubnetOverQuota)
	require.NoError(t, service.SetSubnetQuota("owner", nil))
	_, err = service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(5))
	require.NoError(t, err)
	assert.Equal(t, 100, service.Quota("owner").Subnet)
	assert.Equal(t, 1, service.QuotaDetails("other").Used.Subnet)
	assert.Equal(t, 1, service.QuotaDetails("admin").Used.Subnet)
}

// The default Pecan quota hook runs before the plugin's parent-network lookup
// and IPAM validations. The app must also leave IDs and parent state untouched.
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/app.py#L27-L45
// https://github.com/openstack/neutron/blob/8acc61d783cadb98f377145ffc4ec2e7270b48fc/neutron/pecan_wsgi/hooks/quota_enforcement.py#L32-L76
func TestSubnetQuotaRejectsBeforeNetworkLookupAndPluginMutations(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	limit := 0
	require.NoError(t, service.SetSubnetQuota("owner", &limit))
	before, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	beforeIDs := *generated

	_, err = service.CreateSubnet("owner", fixtureID(999), quotaSubnet(1))
	assert.ErrorIs(t, err, app.ErrSubnetOverQuota)
	_, err = service.CreateSubnet("owner", fixtureID(1000), app.SubnetCreate{})
	assert.ErrorIs(t, err, app.ErrSubnetOverQuota)
	after, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Equal(t, before, after)
	assert.Equal(t, beforeIDs, *generated)
	assert.Zero(t, service.QuotaDetails("owner").Used.Subnet)
	require.NoError(t, service.SetSubnetQuota("fresh", &limit))
	_, err = service.CreateSubnet("fresh", fixtureID(999), quotaSubnet(1))
	assert.ErrorIs(t, err, app.ErrSubnetOverQuota)
	assert.Zero(t, service.QuotaDetails("fresh").Used.SecurityGroup)
	assert.Equal(t, beforeIDs, *generated)

	require.NoError(t, service.SetSubnetQuota("owner", nil))
	_, err = service.CreateSubnet("owner", fixtureID(999), quotaSubnet(1))
	assert.ErrorIs(t, err, app.ErrNetworkNotFound)
}

func TestSubnetQuotaFailedValidationDoesNotConsumeCapacity(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	limit := 2
	require.NoError(t, service.SetSubnetQuota("owner", &limit))
	_, err := service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(1))
	require.NoError(t, err)
	before, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	beforeIDs := *generated

	_, err = service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(1))
	assert.ErrorIs(t, err, app.ErrSubnetOverlap)
	invalid := quotaSubnet(2)
	invalid.AllocationPools = []domain.AllocationPool{{
		Start: netip.MustParseAddr("192.0.2.5"), End: netip.MustParseAddr("192.0.2.10"),
	}}
	_, err = service.CreateSubnet("owner", fixtureID(1000), invalid)
	require.Error(t, err)
	assert.NotErrorIs(t, err, app.ErrSubnetOverQuota)
	after, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Equal(t, before, after)
	assert.Equal(t, beforeIDs, *generated)
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.Subnet)

	_, err = service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(2))
	require.NoError(t, err)
	assert.Equal(t, 2, service.QuotaDetails("owner").Used.Subnet)
}

func TestSubnetQuotaInvalidLimitsPreserveOverride(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 2
	require.NoError(t, service.SetSubnetQuota("owner", &limit))
	for _, invalid := range []int{-2, math.MaxInt32 + 1} {
		assert.ErrorIs(t, service.SetSubnetQuota("owner", &invalid), app.ErrInvalidSubnetQuota)
		assert.Equal(t, 2, service.Quota("owner").Subnet)
	}
	limit = math.MaxInt32
	require.NoError(t, service.SetSubnetQuota("owner", &limit))
	assert.Equal(t, math.MaxInt32, service.Quota("owner").Subnet)
}

func TestSubnetQuotaConcurrentCreationIsAtomic(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 3
	require.NoError(t, service.SetSubnetQuota("owner", &limit))
	results := make(chan error, 16)
	var workers sync.WaitGroup
	for index := range 16 {
		workers.Go(func() {
			_, err := service.CreateSubnet("owner", fixtureID(1000), quotaSubnet(index))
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
		case errors.Is(err, app.ErrSubnetOverQuota):
			rejected++
		default:
			t.Errorf("unexpected create error: %v", err)
		}
	}
	assert.Equal(t, 3, succeeded)
	assert.Equal(t, 13, rejected)
	assert.Equal(t, 3, service.QuotaDetails("owner").Used.Subnet)
	network, err := service.Get("owner", fixtureID(1000))
	require.NoError(t, err)
	assert.Len(t, network.SubnetIDs, 3)
}
