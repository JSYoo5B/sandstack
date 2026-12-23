package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func prefixes(values ...string) []netip.Prefix {
	parsed := make([]netip.Prefix, len(values))
	for i, value := range values {
		parsed[i] = netip.MustParsePrefix(value)
	}
	return parsed
}

func intValue(value int) *int { return &value }

var ownerCaller = app.Caller{ProjectID: "owner"}

func poolSubnet(poolID string, prefixLen *int) app.SubnetCreate {
	return app.SubnetCreate{IPVersion: 4, SubnetPoolID: poolID, PrefixLen: prefixLen, Caller: ownerCaller}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/ipam/subnet_alloc.py#L253-L441
func TestSubnetPoolCreateCompactsPrefixesAndDefaultsBounds(t *testing.T) {
	service, _ := newNetworkQuotaFixture()

	pool, err := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Name: "pool", Prefixes: prefixes("10.0.1.0/24", "10.0.0.0/24", "10.0.0.128/25"),
	})

	require.NoError(t, err)
	assert.Equal(t, prefixes("10.0.0.0/23"), pool.Prefixes)
	assert.Equal(t, 4, pool.IPVersion)
	assert.Equal(t, 8, pool.MinPrefixLen)
	assert.Equal(t, 32, pool.MaxPrefixLen)
	assert.Equal(t, 8, pool.DefaultPrefixLen)
	assert.Nil(t, pool.DefaultQuota)
	assert.Zero(t, pool.RevisionNumber)
	assert.Equal(t, 1, service.QuotaDetails("owner").Used.SubnetPool)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/ipam/subnet_alloc.py#L345-L430
func TestSubnetPoolCreateRejectsInvalidPrefixesAndBounds(t *testing.T) {
	service, _ := newNetworkQuotaFixture()

	_, empty := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{Prefixes: prefixes()})
	_, mixed := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.0.0.0/24", "2001:db8::/48"),
	})
	_, inverted := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.0.0.0/16"), MinPrefixLen: intValue(30), MaxPrefixLen: intValue(24),
	})
	_, tooLong := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.0.0.0/16"), MaxPrefixLen: intValue(33),
	})
	_, defaultBelow := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.0.0.0/16"), MinPrefixLen: intValue(16), DefaultPrefixLen: intValue(12),
	})

	assert.ErrorIs(t, empty, app.ErrSubnetPoolEmptyPrefixes)
	assert.ErrorIs(t, mixed, app.ErrSubnetPoolPrefixVersionMismatch)
	assert.Equal(t, &app.SubnetPoolBoundsError{
		PrefixType: "min_prefixlen", PrefixLen: 30, BasePrefixType: "max_prefixlen", BasePrefixLen: 24,
	}, inverted)
	assert.Equal(t, &app.SubnetPoolBoundsError{
		PrefixType: "max_prefixlen", PrefixLen: 33, BasePrefixType: "ip_version_max", BasePrefixLen: 32,
	}, tooLong)
	assert.Equal(t, &app.SubnetPoolBoundsError{
		PrefixType: "default_prefixlen", PrefixLen: 12, BasePrefixType: "min_prefixlen", BasePrefixLen: 16,
	}, defaultBelow)
	assert.Zero(t, service.QuotaDetails("owner").Used.SubnetPool)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1354-L1364
func TestSubnetPoolAllowsOneDefaultPerFamily(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	_, err := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.0.0.0/16"), IsDefault: true,
	})
	require.NoError(t, err)

	_, duplicate := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.1.0.0/16"), IsDefault: true,
	})
	_, otherFamily := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("2001:db8::/48"), IsDefault: true,
	})

	assert.ErrorIs(t, duplicate, app.ErrSubnetPoolDefaultExists)
	assert.NoError(t, otherFamily)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1249-L1297
func TestSubnetPoolAddressScopeAssociation(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	scope, err := service.CreateAddressScope("owner", app.AddressScopeCreate{Name: "scope", IPVersion: 4})
	require.NoError(t, err)
	private, err := service.CreateAddressScope("other", app.AddressScopeCreate{IPVersion: 4})
	require.NoError(t, err)
	first, err := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.0.0.0/16"), AddressScopeID: scope.ID,
	})
	require.NoError(t, err)

	_, conflict := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.0.128.0/17"), AddressScopeID: scope.ID,
	})
	disjoint, disjointErr := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.1.0.0/16"), AddressScopeID: scope.ID,
	})
	_, version := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("2001:db8::/48"), AddressScopeID: scope.ID,
	})
	_, hidden := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.2.0.0/16"), AddressScopeID: private.ID,
	})
	inUse := service.DeleteAddressScope("owner", ownerCaller, scope.ID)

	assert.ErrorIs(t, conflict, app.ErrAddressScopePrefixConflict)
	require.NoError(t, disjointErr)
	assert.Equal(t, scope.ID, disjoint.AddressScopeID)
	var association *app.SubnetPoolAssociationError
	require.ErrorAs(t, version, &association)
	assert.Equal(t, scope.ID, association.AddressScopeID)
	assert.Equal(t, 4, association.IPVersion)
	assert.Equal(t, &app.AddressScopeLookupError{AddressScopeID: private.ID}, hidden)
	assert.ErrorIs(t, inUse, app.ErrAddressScopeInUse)
	assert.Equal(t, scope.ID, first.AddressScopeID)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_scope_db.py#L82-L92
func TestAddressScopeCannotBeUnshared(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	scope, err := service.CreateAddressScope("owner", app.AddressScopeCreate{IPVersion: 6, Shared: true})
	require.NoError(t, err)
	unshared, shared := false, true

	_, refused := service.UpdateAddressScope("owner", app.Caller{ProjectID: "owner"}, scope.ID, app.AddressScopeUpdate{Shared: &unshared})
	kept, err := service.UpdateAddressScope("owner", app.Caller{ProjectID: "owner"}, scope.ID, app.AddressScopeUpdate{Shared: &shared})

	assert.ErrorIs(t, refused, app.ErrAddressScopeUnshare)
	require.NoError(t, err)
	assert.True(t, kept.Shared)
	visible, err := service.GetAddressScope("other", scope.ID)
	require.NoError(t, err)
	assert.Equal(t, scope, visible)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/ipam/subnet_alloc.py#L92-L185
func TestSubnetAllocationFromPool(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	pool, err := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.10.0.0/24"), DefaultPrefixLen: intValue(26), MinPrefixLen: intValue(24),
	})
	require.NoError(t, err)
	network, err := service.Create("owner", "pooled", false)
	require.NoError(t, err)

	first, err := service.CreateSubnet("owner", network.ID, poolSubnet(pool.ID, nil))
	require.NoError(t, err)
	second, err := service.CreateSubnet("owner", network.ID, poolSubnet(pool.ID, intValue(28)))
	require.NoError(t, err)
	specific := poolSubnet(pool.ID, nil)
	specific.CIDR = netip.MustParsePrefix("10.10.0.128/25")
	third, err := service.CreateSubnet("owner", network.ID, specific)
	require.NoError(t, err)
	_, exhausted := service.CreateSubnet("owner", network.ID, poolSubnet(pool.ID, intValue(26)))
	_, tooLong := service.CreateSubnet("owner", network.ID, poolSubnet(pool.ID, intValue(33)))
	_, tooShort := service.CreateSubnet("owner", network.ID, poolSubnet(pool.ID, intValue(23)))

	assert.Equal(t, netip.MustParsePrefix("10.10.0.0/26"), first.CIDR)
	assert.Equal(t, pool.ID, first.SubnetPoolID)
	assert.Equal(t, netip.MustParseAddr("10.10.0.1"), first.Gateway)
	assert.Equal(t, netip.MustParsePrefix("10.10.0.64/28"), second.CIDR)
	assert.Equal(t, netip.MustParsePrefix("10.10.0.128/25"), third.CIDR)
	assert.Equal(t, &app.SubnetAllocationError{Reason: "Insufficient prefix space to allocate subnet size /26"}, exhausted)
	assert.Equal(t, &app.SubnetPrefixLengthError{PrefixLen: 33, Bound: 32}, tooLong)
	assert.Equal(t, &app.SubnetPrefixLengthError{PrefixLen: 23, Bound: 24, Minimum: true}, tooShort)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L904-L978
func TestSubnetCreateResolvesDefaultPoolAndRequestErrors(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	network, err := service.Create("owner", "pooled", false)
	require.NoError(t, err)
	_, noDefault := service.CreateSubnet("owner", network.ID, app.SubnetCreate{
		IPVersion: 4, UseDefaultSubnetPool: true, Caller: ownerCaller,
	})
	pool, err := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.20.0.0/16"), DefaultPrefixLen: intValue(24), IsDefault: true,
	})
	require.NoError(t, err)

	created, err := service.CreateSubnet("owner", network.ID, app.SubnetCreate{
		IPVersion: 4, UseDefaultSubnetPool: true, Caller: ownerCaller,
	})
	require.NoError(t, err)
	_, both := service.CreateSubnet("owner", network.ID, app.SubnetCreate{
		IPVersion: 4, UseDefaultSubnetPool: true, SubnetPoolID: pool.ID, Caller: ownerCaller,
	})
	_, noCIDR := service.CreateSubnet("owner", network.ID, app.SubnetCreate{IPVersion: 4, Caller: ownerCaller})
	_, cidrAndLength := service.CreateSubnet("owner", network.ID, app.SubnetCreate{
		IPVersion: 4, CIDR: netip.MustParsePrefix("10.30.0.0/24"), PrefixLen: intValue(24), Caller: ownerCaller,
	})
	_, mixed := service.CreateSubnet("owner", network.ID, app.SubnetCreate{
		IPVersion: 4, CIDR: netip.MustParsePrefix("10.30.0.0/24"), Caller: ownerCaller,
	})

	assert.Equal(t, &app.SubnetRequestError{Message: "No default subnetpool found for IPv4"}, noDefault)
	assert.Equal(t, pool.ID, created.SubnetPoolID)
	assert.Equal(t, netip.MustParsePrefix("10.20.0.0/24"), created.CIDR)
	assert.Equal(t, &app.SubnetRequestError{
		Message: "subnetpool_id and use_default_subnetpool cannot both be specified",
	}, both)
	assert.Equal(t, &app.SubnetRequestError{Message: "a subnetpool must be specified in the absence of a cidr"}, noCIDR)
	assert.Equal(t, &app.SubnetRequestError{Message: "cidr and prefixlen must not be supplied together"}, cidrAndLength)
	assert.ErrorIs(t, mixed, app.ErrNetworkSubnetPoolAffinity)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/ipam/subnet_alloc.py#L92-L120
func TestSubnetPoolQuotaCountsPoolOwnerAllocations(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	pool, err := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.40.0.0/16"), DefaultPrefixLen: intValue(24), DefaultQuota: intValue(512),
	})
	require.NoError(t, err)
	network, err := service.Create("owner", "pooled", false)
	require.NoError(t, err)

	_, first := service.CreateSubnet("owner", network.ID, poolSubnet(pool.ID, nil))
	_, second := service.CreateSubnet("owner", network.ID, poolSubnet(pool.ID, nil))
	_, exceeded := service.CreateSubnet("owner", network.ID, poolSubnet(pool.ID, intValue(32)))

	assert.NoError(t, first)
	assert.NoError(t, second)
	assert.ErrorIs(t, exceeded, app.ErrSubnetPoolQuotaExceeded)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1466-L1473
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1803-L1856
func TestSubnetPoolPrefixChangesAndDeleteRespectAllocations(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	pool, err := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.50.0.0/24"), DefaultPrefixLen: intValue(25), MinPrefixLen: intValue(24),
	})
	require.NoError(t, err)
	network, err := service.Create("owner", "pooled", false)
	require.NoError(t, err)
	subnet, err := service.CreateSubnet("owner", network.ID, poolSubnet(pool.ID, nil))
	require.NoError(t, err)

	added, err := service.AddSubnetPoolPrefixes("owner", ownerCaller, pool.ID, prefixes("10.50.1.0/24"))
	require.NoError(t, err)
	_, inUse := service.RemoveSubnetPoolPrefixes("owner", app.Caller{ProjectID: "owner"}, pool.ID, prefixes("10.50.0.0/25"))
	removed, err := service.RemoveSubnetPoolPrefixes("owner", app.Caller{ProjectID: "owner"}, pool.ID, prefixes("10.50.1.0/24"))
	require.NoError(t, err)
	_, notSuperset := service.UpdateSubnetPool("owner", ownerCaller, pool.ID, app.SubnetPoolUpdate{
		Prefixes: prefixes("10.51.0.0/24"),
	})
	blocked := service.DeleteSubnetPool("owner", ownerCaller, pool.ID)
	require.NoError(t, service.DeleteSubnet("owner", subnet.ID))
	deleted := service.DeleteSubnetPool("owner", ownerCaller, pool.ID)

	assert.Equal(t, prefixes("10.50.0.0/23"), added)
	assert.ErrorIs(t, inUse, app.ErrSubnetPoolPrefixesInUse)
	assert.Equal(t, prefixes("10.50.0.0/24"), removed)
	assert.ErrorIs(t, notSuperset, app.ErrSubnetPoolPrefixesNotSuperset)
	assert.ErrorIs(t, blocked, app.ErrSubnetPoolInUse)
	assert.NoError(t, deleted)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/address_scope_db.py#L120-L136
func TestNetworkAddressScopeFollowsPoolSubnets(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	scope, err := service.CreateAddressScope("owner", app.AddressScopeCreate{IPVersion: 4})
	require.NoError(t, err)
	pool, err := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{
		Prefixes: prefixes("10.60.0.0/16"), DefaultPrefixLen: intValue(24), AddressScopeID: scope.ID,
	})
	require.NoError(t, err)
	network, err := service.Create("owner", "scoped", false)
	require.NoError(t, err)
	before, _ := service.NetworkAddressScopes(network.ID)

	_, err = service.CreateSubnet("owner", network.ID, poolSubnet(pool.ID, nil))
	require.NoError(t, err)
	ipv4, ipv6 := service.NetworkAddressScopes(network.ID)

	assert.Empty(t, before)
	assert.Equal(t, scope.ID, ipv4)
	assert.Empty(t, ipv6)
}

func TestResetRemovesSubnetPoolsAndAddressScopes(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	scope, err := service.CreateAddressScope("owner", app.AddressScopeCreate{IPVersion: 4})
	require.NoError(t, err)
	pool, err := service.CreateSubnetPool("owner", ownerCaller, app.SubnetPoolCreate{Prefixes: prefixes("10.70.0.0/16")})
	require.NoError(t, err)

	service.Reset()

	_, scopeErr := service.GetAddressScope("owner", scope.ID)
	_, poolErr := service.GetSubnetPool("owner", pool.ID)
	assert.ErrorIs(t, scopeErr, app.ErrAddressScopeNotFound)
	assert.ErrorIs(t, poolErr, app.ErrSubnetPoolNotFound)
	assert.Zero(t, service.QuotaDetails("owner").Used.SubnetPool)
}
