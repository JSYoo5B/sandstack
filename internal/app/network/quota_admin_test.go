package network_test

import (
	"testing"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/quotasv2.py#L130-L171
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/quota/driver.py#L166-L176
func TestUpdateProjectQuotaStoresLimitsThatEnforcementReads(t *testing.T) {
	service, _ := newNetworkQuotaFixture()

	quota, err := service.UpdateProjectQuota("owner", []app.QuotaLimit{
		{Resource: "network", Limit: 1}, {Resource: "subnetpool", Limit: 4},
	}, false)
	require.NoError(t, err)
	_, createErr := service.Create("owner", "over", false)

	expected := app.DefaultQuota()
	expected.Network = 1
	expected.SubnetPool = 4
	assert.Equal(t, expected, quota)
	assert.Equal(t, expected, service.Quota("owner"))
	assert.Equal(t, expected, service.QuotaDetails("owner").Limit)
	assert.ErrorIs(t, createErr, app.ErrNetworkOverQuota)
	assert.Equal(t, app.DefaultQuota(), service.Quota("other"))
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/quotasv2.py#L150-L167
func TestUpdateProjectQuotaRefusesLimitsBelowUsageUnlessForced(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	_, err := service.Create("owner", "second", false)
	require.NoError(t, err)

	_, refused := service.UpdateProjectQuota("owner", []app.QuotaLimit{
		{Resource: "router", Limit: 5}, {Resource: "network", Limit: 1},
	}, false)
	unchanged := service.Quota("owner")
	unlimited, unlimitedErr := service.UpdateProjectQuota("owner", []app.QuotaLimit{{Resource: "network", Limit: -1}}, false)
	forced, forcedErr := service.UpdateProjectQuota("owner", []app.QuotaLimit{{Resource: "network", Limit: 0}}, true)

	var usageErr *app.QuotaBelowUsageError
	require.ErrorAs(t, refused, &usageErr)
	assert.Equal(t, "Quota limit 1 for network must be greater than or equal to already used 2", usageErr.Error())
	assert.Equal(t, app.DefaultQuota(), unchanged)
	require.NoError(t, unlimitedErr)
	assert.Equal(t, -1, unlimited.Network)
	require.NoError(t, forcedErr)
	assert.Equal(t, 0, forced.Network)
	assert.Equal(t, 2, service.QuotaDetails("owner").Used.Network)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/quota/driver.py#L120-L165
func TestProjectQuotaListAndDeleteCoverEveryOverride(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 3
	require.NoError(t, service.SetRouterQuota("zeta", &limit))
	_, err := service.UpdateProjectQuota("alpha", []app.QuotaLimit{{Resource: "port", Limit: 7}}, false)
	require.NoError(t, err)

	listed := service.ListProjectQuotas()
	deleteErr := service.DeleteProjectQuota("zeta")
	missingErr := service.DeleteProjectQuota("zeta")
	remaining := service.ListProjectQuotas()

	alpha := app.DefaultQuota()
	alpha.Port = 7
	zeta := app.DefaultQuota()
	zeta.Router = 3
	assert.Equal(t, []app.ProjectQuota{{ProjectID: "alpha", Limits: alpha}, {ProjectID: "zeta", Limits: zeta}}, listed)
	require.NoError(t, deleteErr)
	assert.ErrorIs(t, missingErr, app.ErrProjectQuotaNotFound)
	assert.Equal(t, []app.ProjectQuota{{ProjectID: "alpha", Limits: alpha}}, remaining)
	assert.Equal(t, app.DefaultQuota(), service.Quota("zeta"))
}
