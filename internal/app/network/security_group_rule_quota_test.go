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

func quotaSecurityGroupRule(port int) domain.SecurityGroupRule {
	minimum, maximum := port, port
	return domain.SecurityGroupRule{
		Direction: "ingress", EtherType: "IPv4", Protocol: "tcp",
		PortRangeMin: &minimum, PortRangeMax: &maximum,
	}
}

// Public requests reserve the whole batch before plugin resource lookups.
// Generated templates separately enforce their requested rule count.
// https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/pecan_wsgi/hooks/quota_enforcement.py#L32-L76
func TestSecurityGroupRuleQuotaDefaultBulkAtomicityAndDeletionRecovery(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	group, err := service.CreateSecurityGroup("owner", "custom", "", true)
	require.NoError(t, err)
	require.Equal(t, 6, service.QuotaDetails("owner").Used.SecurityGroupRule)
	rules := make([]domain.SecurityGroupRule, 94)
	for index := range rules {
		rules[index] = quotaSecurityGroupRule(index + 1)
	}
	created, err := service.CreateSecurityGroupRules("owner", group.ID, rules)
	require.NoError(t, err)
	require.Len(t, created, 94)
	assert.Equal(t, 100, service.QuotaDetails("owner").Used.SecurityGroupRule)
	beforeIDs := *generated
	before, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)

	_, err = service.CreateSecurityGroupRule("owner", "missing", quotaSecurityGroupRule(95))
	assert.ErrorIs(t, err, app.ErrSecurityGroupRuleOverQuota)
	_, err = service.CreateSecurityGroupRules("owner", group.ID,
		[]domain.SecurityGroupRule{quotaSecurityGroupRule(95), quotaSecurityGroupRule(96)})
	assert.ErrorIs(t, err, app.ErrSecurityGroupRuleOverQuota)
	after, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	assert.Equal(t, before, after)
	assert.Equal(t, beforeIDs, *generated)

	require.NoError(t, service.DeleteSecurityGroupRule("owner", created[0].Rule.ID))
	_, err = service.CreateSecurityGroupRule("owner", group.ID, quotaSecurityGroupRule(95))
	require.NoError(t, err)
	assert.Equal(t, 100, service.QuotaDetails("owner").Used.SecurityGroupRule)
}

func TestSecurityGroupRuleQuotaBulkFailureDoesNotPublishPartialRules(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	group, err := service.CreateSecurityGroup("owner", "custom", "", true)
	require.NoError(t, err)
	limit := 7
	require.NoError(t, service.SetSecurityGroupRuleQuota("owner", &limit))
	beforeIDs := *generated
	_, err = service.CreateSecurityGroupRules("owner", group.ID,
		[]domain.SecurityGroupRule{quotaSecurityGroupRule(10), quotaSecurityGroupRule(11)})
	assert.ErrorIs(t, err, app.ErrSecurityGroupRuleOverQuota)
	assert.Equal(t, 6, service.QuotaDetails("owner").Used.SecurityGroupRule)
	assert.Equal(t, beforeIDs, *generated)

	_, err = service.CreateSecurityGroupRule("owner", group.ID, quotaSecurityGroupRule(10))
	require.NoError(t, err)
	limit = 9
	require.NoError(t, service.SetSecurityGroupRuleQuota("owner", &limit))
	_, err = service.CreateSecurityGroupRules("owner", group.ID,
		[]domain.SecurityGroupRule{quotaSecurityGroupRule(11), quotaSecurityGroupRule(10)})
	assert.ErrorIs(t, err, app.ErrSecurityGroupRuleExists)
	assert.Equal(t, 7, service.QuotaDetails("owner").Used.SecurityGroupRule)
}

func TestSecurityGroupRuleQuotaGeneratedDefaultsHaveIndependentChecks(t *testing.T) {
	service, generated := newNetworkQuotaFixture()
	limit := 4
	require.NoError(t, service.SetSecurityGroupRuleQuota("fresh", &limit))
	_, err := service.CreateSecurityGroup("fresh", "custom", "", true)
	assert.ErrorIs(t, err, app.ErrSecurityGroupRuleOverQuota)
	assert.Equal(t, 5, *generated, "only the implicit default group reserved IDs")
	assert.Equal(t, 1, service.QuotaDetails("fresh").Used.SecurityGroup)
	assert.Equal(t, 4, service.QuotaDetails("fresh").Used.SecurityGroupRule)
	groups, err := service.ListSecurityGroups("fresh", app.SecurityGroupFilter{})
	require.NoError(t, err)
	require.Len(t, groups, 1)
	assert.Len(t, groups[0].Rules, 4)

	limit = 6
	require.NoError(t, service.SetSecurityGroupRuleQuota("fresh", &limit))
	group, err := service.CreateSecurityGroup("fresh", "retry", "", true)
	require.NoError(t, err)
	assert.Len(t, group.Rules, 2)
	assert.Equal(t, 6, service.QuotaDetails("fresh").Used.SecurityGroupRule)
	limit = 0
	require.NoError(t, service.SetSecurityGroupRuleQuota("fresh", &limit))
	_, err = service.ListSecurityGroups("fresh", app.SecurityGroupFilter{})
	require.NoError(t, err, "an existing default is returned without a new reservation")
	_, err = service.ListSecurityGroupRules("fresh", app.SecurityGroupRuleFilter{})
	require.NoError(t, err)

	limit = 0
	require.NoError(t, service.SetSecurityGroupQuota("other", &limit))
	_, err = service.CreateSecurityGroup("other", "blocked", "", true)
	assert.ErrorIs(t, err, app.ErrSecurityGroupOverQuota)
	assert.Zero(t, service.QuotaDetails("other").Used.SecurityGroupRule)
}

func TestSecurityGroupRuleQuotaFreshDefaultFailurePropagatesWithoutIDs(t *testing.T) {
	for _, operation := range []string{"groups", "group-page", "rules", "rule-page", "project-groups", "network", "port"} {
		t.Run(operation, func(t *testing.T) {
			service, generated := newNetworkQuotaFixture()
			_, err := service.CreateRBACPolicy("owner", shareRequest(fixtureID(1000), "fresh"))
			require.NoError(t, err)
			limit := 3
			require.NoError(t, service.SetSecurityGroupRuleQuota("fresh", &limit))
			beforeIDs := *generated

			switch operation {
			case "groups":
				_, err = service.ListSecurityGroups("fresh", app.SecurityGroupFilter{})
			case "group-page":
				_, err = service.ListSecurityGroupsPage("fresh", app.SecurityGroupFilter{}, app.SecurityGroupPageOptions{})
			case "rules":
				_, err = service.ListSecurityGroupRules("fresh", app.SecurityGroupRuleFilter{})
			case "rule-page":
				_, err = service.ListSecurityGroupRulesPage("fresh", app.SecurityGroupRuleFilter{}, app.PageOptions{})
			case "project-groups":
				_, err = service.ListSecurityGroups("fresh", app.SecurityGroupFilter{})
			case "network":
				_, err = service.Create("fresh", "no-default", false)
			case "port":
				_, err = service.CreatePort("fresh", fixtureID(1000), "no-default", false, nil)
			}
			assert.ErrorIs(t, err, app.ErrSecurityGroupRuleOverQuota)
			assert.Equal(t, beforeIDs, *generated)
			assert.Zero(t, service.QuotaDetails("fresh").Used.SecurityGroup)
			assert.Zero(t, service.QuotaDetails("fresh").Used.SecurityGroupRule)
			assert.Zero(t, service.QuotaDetails("fresh").Used.Port)
			assert.Zero(t, service.QuotaDetails("fresh").Used.Network)
		})
	}
}

func TestSecurityGroupRuleQuotaOverridesIsolationAndReset(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	limit := 6
	require.NoError(t, service.SetSecurityGroupRuleQuota("owner", &limit))
	group, err := service.CreateSecurityGroup("owner", "custom", "", true)
	require.NoError(t, err)
	_, err = service.CreateSecurityGroup("other", "foreign", "", true)
	require.NoError(t, err)
	assert.Equal(t, 6, service.QuotaDetails("owner").Used.SecurityGroupRule)
	assert.Equal(t, 6, service.QuotaDetails("other").Used.SecurityGroupRule)
	for _, invalid := range []int{-2, math.MaxInt32 + 1} {
		assert.ErrorIs(t, service.SetSecurityGroupRuleQuota("owner", &invalid), app.ErrInvalidSecurityGroupRuleQuota)
		assert.Equal(t, 6, service.Quota("owner").SecurityGroupRule)
	}
	limit = math.MaxInt32
	require.NoError(t, service.SetSecurityGroupRuleQuota("owner", &limit))
	assert.Equal(t, math.MaxInt32, service.Quota("owner").SecurityGroupRule)
	limit = -1
	require.NoError(t, service.SetSecurityGroupRuleQuota("owner", &limit))
	limit = 0
	_, err = service.CreateSecurityGroupRule("owner", group.ID, quotaSecurityGroupRule(10))
	require.NoError(t, err)
	assert.Equal(t, -1, service.Quota("owner").SecurityGroupRule)
	require.NoError(t, service.SetSecurityGroupRuleQuota("owner", nil))
	assert.Equal(t, 100, service.Quota("owner").SecurityGroupRule)
	require.NoError(t, service.SetSecurityGroupRuleQuota("other", &limit))

	service.Reset()

	assert.Equal(t, app.DefaultQuota(), service.Quota("owner"))
	assert.Equal(t, app.DefaultQuota(), service.Quota("other"))
	assert.Equal(t, 4, service.QuotaDetails("owner").Used.SecurityGroupRule)
	assert.Zero(t, service.QuotaDetails("other").Used.SecurityGroupRule)
}

func TestSecurityGroupRuleQuotaConcurrentRequestsAreAtomic(t *testing.T) {
	service, _ := newNetworkQuotaFixture()
	group, err := service.CreateSecurityGroup("owner", "custom", "", true)
	require.NoError(t, err)
	limit := 8
	require.NoError(t, service.SetSecurityGroupRuleQuota("owner", &limit))
	results := make(chan error, 16)
	var workers sync.WaitGroup
	for index := range 16 {
		workers.Go(func() {
			_, err := service.CreateSecurityGroupRule("owner", group.ID, quotaSecurityGroupRule(index+1))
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
		case errors.Is(err, app.ErrSecurityGroupRuleOverQuota):
			rejected++
		default:
			t.Errorf("unexpected rule creation error: %v", err)
		}
	}
	assert.Equal(t, 2, succeeded)
	assert.Equal(t, 14, rejected)
	assert.Equal(t, 8, service.QuotaDetails("owner").Used.SecurityGroupRule)
}
