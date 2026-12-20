package compute_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/compute"
	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

func newComputePolicy(t *testing.T) *app.Policy {
	t.Helper()
	computePolicy, err := app.NewPolicy()
	require.NoError(t, err)
	return computePolicy
}

func projectCredentials(roles ...string) app.Credentials {
	return app.Credentials{UserID: "user", ProjectID: "project", Roles: roles}
}

func TestPolicySeparatesProjectReaderAndMemberRules(t *testing.T) {
	computePolicy := newComputePolicy(t)
	reader := projectCredentials("reader")
	member := projectCredentials("member", "reader")
	own := policy.Target{"project_id": "project"}

	readerShow := computePolicy.Authorize("os_compute_api:servers:show", reader, own)
	readerStop := computePolicy.Authorize("os_compute_api:servers:stop", reader, own)
	memberStop := computePolicy.Authorize("os_compute_api:servers:stop", member, own)
	readerList := computePolicy.Authorize("os_compute_api:servers:detail", reader, nil)

	assert.NoError(t, readerShow)
	assert.EqualError(t, readerStop, "Policy doesn't allow os_compute_api:servers:stop to be performed.")
	assert.NoError(t, memberStop)
	assert.NoError(t, readerList)
}

func TestPolicyMatchesRolesWithoutCase(t *testing.T) {
	computePolicy := newComputePolicy(t)

	err := computePolicy.Authorize(
		"os_compute_api:servers:delete", projectCredentials("Member"), policy.Target{"project_id": "project"},
	)

	assert.NoError(t, err)
}

func TestPolicyRequiresTheTargetProjectForNonAdmins(t *testing.T) {
	computePolicy := newComputePolicy(t)
	other := policy.Target{"project_id": "other"}

	memberShow := computePolicy.Authorize("os_compute_api:servers:show", projectCredentials("member", "reader"), other)
	managerShow := computePolicy.Authorize("os_compute_api:servers:show", projectCredentials("manager"), other)
	missingProject := computePolicy.Authorize(
		"os_compute_api:servers:show", projectCredentials("reader"), policy.Target{},
	)

	assert.Error(t, memberShow)
	assert.Error(t, managerShow)
	assert.Error(t, missingProject)
}

func TestPolicyAllowsProjectScopedAdminsOnAnyProject(t *testing.T) {
	computePolicy := newComputePolicy(t)
	admin := app.Credentials{UserID: "admin", ProjectID: "admin-project", Roles: []string{"admin"}}
	other := policy.Target{"project_id": "other", "user_id": "someone"}

	assert.True(t, computePolicy.IsAdmin(admin))
	assert.NoError(t, computePolicy.Authorize("os_compute_api:servers:delete", admin, other))
	assert.NoError(t, computePolicy.Authorize("os_compute_api:os-shelve:shelve_offload", admin, other))
	assert.NoError(t, computePolicy.Authorize("os_compute_api:os-keypairs:show", admin, other))
	assert.NoError(t, computePolicy.Authorize("os_compute_api:limits:other_project", admin, nil))
}

func TestPolicyRefusesNonProjectTokensByScope(t *testing.T) {
	computePolicy := newComputePolicy(t)
	system := app.Credentials{UserID: "admin", System: true, Roles: []string{"admin", "member", "reader"}}
	domain := app.Credentials{UserID: "admin", DomainID: "default", Roles: []string{"admin"}}

	systemShow := computePolicy.Authorize("os_compute_api:servers:show", system, policy.Target{"project_id": "p"})
	domainZones := computePolicy.Authorize("os_compute_api:os-availability-zone:list", domain, policy.Target{})

	assert.True(t, computePolicy.IsAdmin(system))
	assert.EqualError(t, systemShow, "Policy doesn't allow os_compute_api:servers:show to be performed.")
	assert.EqualError(t, domainZones,
		"Policy doesn't allow os_compute_api:os-availability-zone:list to be performed.")
}

func TestPolicyAdminOnlyRulesRefuseProjectMembers(t *testing.T) {
	computePolicy := newComputePolicy(t)
	member := projectCredentials("member", "reader", "manager")
	own := policy.Target{"project_id": "project", "user_id": "user"}

	for _, rule := range []string{
		"os_compute_api:os-shelve:shelve_offload",
		"os_compute_api:os-availability-zone:detail",
		"os_compute_api:os-lock-server:unlock:unlock_override",
		"os_compute_api:limits:other_project",
		"os_compute_api:os-hypervisors:list",
		"os_compute_api:os-hypervisors:list-detail",
		"os_compute_api:os-hypervisors:show",
		"os_compute_api:os-hypervisors:statistics",
		"os_compute_api:os-hypervisors:uptime",
		"os_compute_api:os-hypervisors:search",
		"os_compute_api:os-hypervisors:servers",
	} {
		assert.EqualError(t, computePolicy.Authorize(rule, member, own),
			"Policy doesn't allow "+rule+" to be performed.", rule)
	}
	assert.False(t, computePolicy.IsAdmin(member))
}

func TestPolicyAllowsAnyProjectTokenOnOpenRules(t *testing.T) {
	computePolicy := newComputePolicy(t)
	roleless := projectCredentials()

	assert.NoError(t, computePolicy.Authorize("os_compute_api:limits", roleless, policy.Target{}))
	assert.NoError(t, computePolicy.Authorize("os_compute_api:os-availability-zone:list", roleless, policy.Target{}))
	assert.Error(t, computePolicy.Authorize("os_compute_api:servers:index", roleless, nil))
}

func TestPolicyLimitsKeyPairsToTheTargetUser(t *testing.T) {
	computePolicy := newComputePolicy(t)
	reader := projectCredentials("reader")

	own := computePolicy.Authorize("os_compute_api:os-keypairs:create", reader, policy.Target{"user_id": "user"})
	other := computePolicy.Authorize("os_compute_api:os-keypairs:create", reader, policy.Target{"user_id": "other"})

	assert.NoError(t, own)
	assert.EqualError(t, other, "Policy doesn't allow os_compute_api:os-keypairs:create to be performed.")
}

func TestPolicyRefusesUnknownRules(t *testing.T) {
	computePolicy := newComputePolicy(t)

	err := computePolicy.Authorize("os_compute_api:os-aggregates:index", projectCredentials("admin"), nil)

	assert.EqualError(t, err, "Policy doesn't allow os_compute_api:os-aggregates:index to be performed.")
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/servers.py#L59-L97
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/extended_server_attributes.py#L23-L70
func TestPolicyKeepsCrossProjectListingAndExtendedAttributesForAdmins(t *testing.T) {
	computePolicy := newComputePolicy(t)
	member := projectCredentials("member", "reader", "manager")
	admin := app.Credentials{UserID: "admin", ProjectID: "admin-project", Roles: []string{"admin"}}
	system := app.Credentials{UserID: "admin", System: true, Roles: []string{"admin"}}
	domain := app.Credentials{UserID: "admin", DomainID: "default", Roles: []string{"admin"}}

	for _, rule := range []string{
		"os_compute_api:servers:index:get_all_tenants",
		"os_compute_api:servers:detail:get_all_tenants",
		"os_compute_api:servers:allow_all_filters",
		"os_compute_api:os-extended-server-attributes",
	} {
		refusal := "Policy doesn't allow " + rule + " to be performed."

		assert.NoError(t, computePolicy.Authorize(rule, admin, nil), rule)
		assert.EqualError(t, computePolicy.Authorize(rule, member, nil), refusal)
		assert.EqualError(t, computePolicy.Authorize(rule, system, nil), refusal)
		assert.EqualError(t, computePolicy.Authorize(rule, domain, nil), refusal)
	}
}
