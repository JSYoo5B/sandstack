package network_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func bulkRule(port int) domain.SecurityGroupRule {
	return domain.SecurityGroupRule{
		Direction: "ingress", EtherType: "IPv4", Protocol: "tcp",
		PortRangeMin: &port, PortRangeMax: &port,
	}
}

func bulkRuleFixture(t *testing.T, generator func() string) (*app.Service, domain.SecurityGroup) {
	t.Helper()
	service := app.New(domain.Network{ID: "network", ProjectID: "owner"}, generator)
	groups := listSecurityGroups(t, service, "owner", app.SecurityGroupFilter{})
	require.Len(t, groups, 1)
	return service, groups[0]
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/securitygroups_db.py#L415-L437
func TestBulkSecurityGroupRulesPublishCompleteBatchAndPreserveDefaults(t *testing.T) {
	next := 0
	service, group := bulkRuleFixture(t, func() string { next++; return fixtureID(next) })
	input := []domain.SecurityGroupRule{bulkRule(22), bulkRule(443)}

	created, err := service.CreateSecurityGroupRules("owner", group.ID, input)

	require.NoError(t, err)
	require.Len(t, created, 2)
	assert.Equal(t, fixtureID(1), created[0].Rule.ID)
	assert.Equal(t, fixtureID(2), created[1].Rule.ID)
	got, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	assert.Equal(t, group.Rules, got.Rules[:len(group.Rules)])
	assert.Equal(t, append(group.Rules, created[0].Rule, created[1].Rule), got.Rules)
	for _, detail := range created {
		assert.Equal(t, group.ID, detail.GroupID)
		assert.Equal(t, "owner", detail.ProjectID)
		assert.True(t, detail.BelongsToDefault)
		read, err := service.GetSecurityGroupRule("owner", detail.Rule.ID)
		require.NoError(t, err)
		assert.Equal(t, detail, read)
	}
	*input[0].PortRangeMin = 99
	*created[1].Rule.PortRangeMax = 99
	unchanged, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	assert.Equal(t, 22, *unchanged.Rules[4].PortRangeMin)
	assert.Equal(t, 443, *unchanged.Rules[5].PortRangeMax)
}

func TestBulkSecurityGroupRulesValidateBeforeAllocatingOrPublishing(t *testing.T) {
	tests := []struct {
		name  string
		rules []domain.SecurityGroupRule
		want  error
	}{
		{"empty", nil, app.ErrEmptySecurityGroupRules},
		{"duplicate within request", []domain.SecurityGroupRule{bulkRule(22), bulkRule(22)}, app.ErrDuplicateSecurityGroupRuleInPost},
		{"duplicate existing", []domain.SecurityGroupRule{bulkRule(22), {Direction: "egress", EtherType: "IPv4"}}, app.ErrSecurityGroupRuleExists},
		{"missing remote group", []domain.SecurityGroupRule{bulkRule(22), {RemoteGroupID: "missing"}}, app.ErrSecurityGroupNotFound},
		{"remote validation before duplicates", []domain.SecurityGroupRule{bulkRule(22), bulkRule(22), {RemoteGroupID: "missing"}}, app.ErrSecurityGroupNotFound},
		{"request duplicates before existing", []domain.SecurityGroupRule{
			{Direction: "egress", EtherType: "IPv4"}, {Direction: "egress", EtherType: "IPv4"},
		}, app.ErrDuplicateSecurityGroupRuleInPost},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			service, group := bulkRuleFixture(t, func() string { calls++; return fixtureID(calls) })

			created, err := service.CreateSecurityGroupRules("owner", group.ID, test.rules)

			assert.ErrorIs(t, err, test.want)
			assert.Nil(t, created)
			assert.Zero(t, calls)
			got, err := service.GetSecurityGroup("owner", group.ID)
			require.NoError(t, err)
			assert.Equal(t, group, got)
			assert.Len(t, listSecurityGroupRules(t, service, "owner", app.SecurityGroupRuleFilter{}), len(group.Rules))
		})
	}
	service, group := bulkRuleFixture(t, nil)
	_, err := service.CreateSecurityGroupRules("foreign", group.ID, []domain.SecurityGroupRule{bulkRule(22)})
	assert.ErrorIs(t, err, app.ErrSecurityGroupRuleForbidden)
	_, err = service.CreateSecurityGroupRules("owner", "missing", []domain.SecurityGroupRule{bulkRule(22)})
	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
}

func TestBulkSecurityGroupRulesRejectForeignRemoteGroupWithoutPublishing(t *testing.T) {
	next := 0
	service, group := bulkRuleFixture(t, func() string { next++; return fixtureID(next) })
	remote, err := service.CreateSecurityGroup("foreign", "remote", "", true)
	require.NoError(t, err)
	callsBefore := next
	rules := []domain.SecurityGroupRule{bulkRule(22), bulkRule(443)}
	rules[1].RemoteGroupID = remote.ID

	_, err = service.CreateSecurityGroupRules("owner", group.ID, rules)

	assert.ErrorIs(t, err, app.ErrSecurityGroupNotFound)
	assert.Equal(t, callsBefore, next)
	got, err := service.GetSecurityGroup("owner", group.ID)
	require.NoError(t, err)
	assert.Equal(t, group, got)
	foreign, err := service.GetSecurityGroup("foreign", remote.ID)
	require.NoError(t, err)
	assert.Equal(t, remote, foreign)
}

func TestBulkSecurityGroupRulesReserveDistinctIDsBeforePublishing(t *testing.T) {
	for _, broken := range []string{"", fixtureID(1)} {
		t.Run("second ID "+broken, func(t *testing.T) {
			calls := 0
			service, group := bulkRuleFixture(t, func() string {
				calls++
				if calls == 1 {
					return fixtureID(1)
				}
				return broken
			})

			created, err := service.CreateSecurityGroupRules("owner", group.ID,
				[]domain.SecurityGroupRule{bulkRule(22), bulkRule(443)})

			assert.ErrorIs(t, err, app.ErrNetworkIDGeneration)
			assert.Nil(t, created)
			got, err := service.GetSecurityGroup("owner", group.ID)
			require.NoError(t, err)
			assert.Equal(t, group, got)
			_, err = service.GetSecurityGroupRule("owner", fixtureID(1))
			assert.ErrorIs(t, err, app.ErrSecurityGroupRuleNotFound)
		})
	}
	ids := []string{fixtureID(1), fixtureID(1), fixtureID(2)}
	service, group := bulkRuleFixture(t, func() string { id := ids[0]; ids = ids[1:]; return id })
	created, err := service.CreateSecurityGroupRules("owner", group.ID,
		[]domain.SecurityGroupRule{bulkRule(22), bulkRule(443)})
	require.NoError(t, err)
	assert.NotEqual(t, created[0].Rule.ID, created[1].Rule.ID)
}

func TestSecurityGroupRulePortRangesDoNotAliasStore(t *testing.T) {
	for _, boundary := range []string{"input", "create result", "rule get", "rule list", "group get", "group list"} {
		t.Run(boundary, func(t *testing.T) {
			service, group := bulkRuleFixture(t, func() string { return fixtureID(1) })
			input := bulkRule(22)
			created, err := service.CreateSecurityGroupRule("owner", group.ID, input)
			require.NoError(t, err)
			var selected domain.SecurityGroupRule
			switch boundary {
			case "input":
				selected = input
			case "create result":
				selected = created.Rule
			case "rule get":
				read, err := service.GetSecurityGroupRule("owner", created.Rule.ID)
				require.NoError(t, err)
				selected = read.Rule
			case "rule list":
				listed := listSecurityGroupRules(t, service, "owner", app.SecurityGroupRuleFilter{IDs: []string{created.Rule.ID}})
				require.Len(t, listed, 1)
				selected = listed[0].Rule
			case "group get":
				read, err := service.GetSecurityGroup("owner", group.ID)
				require.NoError(t, err)
				selected = read.Rules[4]
			case "group list":
				listed := listSecurityGroups(t, service, "owner", app.SecurityGroupFilter{IDs: []string{group.ID}})
				require.Len(t, listed, 1)
				selected = listed[0].Rules[4]
			}
			*selected.PortRangeMin = 99
			*selected.PortRangeMax = 100

			got, err := service.GetSecurityGroupRule("owner", created.Rule.ID)
			require.NoError(t, err)
			assert.Equal(t, 22, *got.Rule.PortRangeMin)
			assert.Equal(t, 22, *got.Rule.PortRangeMax)
		})
	}
}
