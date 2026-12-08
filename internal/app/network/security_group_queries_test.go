package network_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func listSecurityGroups(
	t testing.TB, service *app.Service, projectID string, filter app.SecurityGroupFilter,
) []domain.SecurityGroup {
	t.Helper()
	groups, err := service.ListSecurityGroups(projectID, filter)
	require.NoError(t, err)
	return groups
}

func listSecurityGroupsPage(
	t testing.TB, service *app.Service, projectID string, filter app.SecurityGroupFilter, options app.SecurityGroupPageOptions,
) app.Page[domain.SecurityGroup] {
	t.Helper()
	page, err := service.ListSecurityGroupsPage(projectID, filter, options)
	require.NoError(t, err)
	return page
}

func listSecurityGroupRules(
	t testing.TB, service *app.Service, projectID string, filter app.SecurityGroupRuleFilter,
) []app.SecurityGroupRuleDetail {
	t.Helper()
	rules, err := service.ListSecurityGroupRules(projectID, filter)
	require.NoError(t, err)
	return rules
}

func listSecurityGroupRulesPage(
	t testing.TB, service *app.Service, projectID string, filter app.SecurityGroupRuleFilter, options app.PageOptions,
) app.Page[app.SecurityGroupRuleDetail] {
	t.Helper()
	page, err := service.ListSecurityGroupRulesPage(projectID, filter, options)
	require.NoError(t, err)
	return page
}
