package network_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

func TestQuotaReportsNeutronDefaults(t *testing.T) {
	_, _, _, service := newExternalNetworkFixture("203.0.113.0/29")

	quota := service.Quota("owner")

	assert.Equal(t, app.QuotaSet{
		Network: 100, Subnet: 100, SubnetPool: -1, Port: 500, Router: 10, RouterRoute: 30,
		FloatingIP: 50, SecurityGroup: 10, SecurityGroupRule: 100, RBACPolicy: 10, Trunk: -1,
	}, quota)
	assert.Equal(t, quota, app.DefaultQuota())
}

func TestQuotaDetailsCountProjectResources(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/29")
	subnet, err := service.CreateSubnet(seed.ProjectID, seed.ID, app.SubnetCreate{
		CIDR: netip.MustParsePrefix("10.0.0.0/24"),
	})
	require.NoError(t, err)
	_, err = service.CreatePort(seed.ProjectID, seed.ID, "port", false, &subnet.ID)
	require.NoError(t, err)
	_, err = service.CreateRouterWithGateway(seed.ProjectID, "router", "", true,
		app.RouterGatewayUpdate{NetworkID: external.ID})
	require.NoError(t, err)
	_, err = service.CreateFloatingIP(seed.ProjectID, app.FloatingIPCreate{NetworkID: external.ID})
	require.NoError(t, err)
	_, err = service.CreateSecurityGroup(seed.ProjectID, "custom", "", true)
	require.NoError(t, err)
	_, err = service.Create("other", "other", false)
	require.NoError(t, err)

	details := service.QuotaDetails(seed.ProjectID)
	other := service.QuotaDetails("other")
	admin := service.QuotaDetails(external.ProjectID)

	assert.Equal(t, app.DefaultQuota(), details.Limit)
	assert.Equal(t, app.QuotaSet{
		Network: 1, Subnet: 1, Port: 1, Router: 1, FloatingIP: 1,
		SecurityGroup: 2, SecurityGroupRule: 6,
	}, details.Used)
	assert.Equal(t, app.QuotaSet{Network: 1, SecurityGroup: 1, SecurityGroupRule: 4}, other.Used)
	assert.Equal(t, app.QuotaSet{Network: 1, Subnet: 1, RBACPolicy: 1}, admin.Used)
}

func TestQuotaDetailsDoNotCreateDefaultSecurityGroup(t *testing.T) {
	_, _, _, service := newExternalNetworkFixture("203.0.113.0/29")

	before := service.QuotaDetails("fresh")
	groups := listSecurityGroups(t, service, "fresh", app.SecurityGroupFilter{})
	after := service.QuotaDetails("fresh")

	assert.Equal(t, app.QuotaSet{}, before.Used)
	require.Len(t, groups, 1)
	assert.Equal(t, app.QuotaSet{SecurityGroup: 1, SecurityGroupRule: 4}, after.Used)
}
