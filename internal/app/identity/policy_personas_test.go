package identity

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

func personaTarget(domain, project, user string) policy.Target {
	return policy.Target{
		"user_id": user, "project_id": project, "domain_id": domain,
		"target.domain_id": domain, "target.domain.id": domain,
		"target.user.id": user, "target.user.domain_id": domain,
		"target.project.id": project, "target.project.domain_id": domain,
		"target.group.domain_id": domain,
		"target.role.name":       "member", "target.role.domain_id": nil,
		"target.credential.user_id": user, "target.token.user_id": user,
		"target.trust.trustor_user_id": user, "target.trust.trustee_user_id": user,
		"target.limit.domain.id": domain, "target.limit.project.domain_id": domain,
		"target.limit.project_id": project,
	}
}

func personaCredentials(code string) map[string]any {
	roles := map[byte][]string{
		'A': {"admin", "manager", "member", "reader"},
		'G': {"manager", "member", "reader"},
		'M': {"member", "reader"},
		'R': {"reader"},
	}
	credentials := policy.Credentials{UserID: "caller", Roles: roles[code[1]]}
	switch code[0] {
	case 'S':
		credentials.SystemScope = "all"
	case 'D':
		credentials.DomainID = "own"
		credentials.Extra = map[string]any{"token": map[string]any{"domain": map[string]any{"id": "own"}}}
	case 'P':
		credentials.ProjectID, credentials.ProjectDomainID = "own-project", "own"
		credentials.Extra = map[string]any{"token": map[string]any{
			"project": map[string]any{"domain": map[string]any{"id": "own"}},
		}}
	}
	return credentials.Values()
}

func TestKeystoneDefaultPolicyByPersona(t *testing.T) {
	enforcer, err := policy.NewEnforcer(policyRules)
	require.NoError(t, err)
	personas := strings.Fields("SA SR DA DG DM DR PA PG PM PR")
	targets := []struct {
		name   string
		values policy.Target
	}{
		{"own domain", personaTarget("own", "own-project", "other")},
		{"caller", personaTarget("own", "own-project", "caller")},
		{"other domain", personaTarget("other", "other-project", "other")},
	}
	cases := []struct{ rule, own, caller, other string }{
		{"get_access_rule", "SA SR", "SA SR PA PG PM PR", "SA SR"},
		{"list_access_rules", "SA SR", "SA SR PA PG PM PR", "SA SR"},
		{"delete_access_rule", "SA", "SA SR PA PG PM PR", "SA"},
		{"authorize_request_token", "PA", "PA", "PA"},
		{"get_access_token", "PA", "PA", "PA"},
		{"get_access_token_role", "PA", "PA", "PA"},
		{"list_access_tokens", "PA", "PA", "PA"},
		{"list_access_token_roles", "PA", "PA", "PA"},
		{"delete_access_token", "PA", "PA", "PA"},
		{"get_application_credential", "SA SR PA", "SA SR PA PG PM PR", "SA SR PA"},
		{"list_application_credentials", "SA SR PA", "SA SR PA PG PM PR", "SA SR PA"},
		{"create_application_credential", "", "PA PG PM PR", ""},
		{"delete_application_credential", "SA PA", "SA SR PA PG PM PR", "SA PA"},
		{"get_auth_catalog", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"get_auth_projects", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"get_auth_domains", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"get_auth_system", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"get_consumer", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_consumers", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"create_consumer", "SA PA", "SA PA", "SA PA"},
		{"update_consumer", "SA PA", "SA PA", "SA PA"},
		{"delete_consumer", "SA PA", "SA PA", "SA PA"},
		{"get_credential", "SA SR DA PA", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"list_credentials", "SA SR DA PA", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"create_credential", "SA DA PA", "SA SR DA DG DM DR PA PG PM PR", "SA DA PA"},
		{"update_credential", "SA DA PA", "SA SR DA DG DM DR PA PG PM PR", "SA DA PA"},
		{"delete_credential", "SA DA PA", "SA SR DA DG DM DR PA PG PM PR", "SA DA PA"},
		{"get_domain", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"list_domains", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA", "SA SR DA PA"},
		{"create_domain", "SA PA", "SA PA", "SA PA"},
		{"update_domain", "SA PA", "SA PA", "SA PA"},
		{"delete_domain", "SA PA", "SA PA", "SA PA"},
		{"create_domain_config", "SA PA", "SA PA", "SA PA"},
		{"get_domain_config", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"get_security_compliance_domain_config", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"update_domain_config", "SA PA", "SA PA", "SA PA"},
		{"delete_domain_config", "SA PA", "SA PA", "SA PA"},
		{"get_domain_config_default", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"ec2_get_credential", "SA SR PA", "SA SR PA PG PM PR", "SA SR PA"},
		{"ec2_list_credentials", "SA SR PA", "SA SR PA PG PM PR", "SA SR PA"},
		{"ec2_create_credential", "SA PA", "SA PA PG PM", "SA PA"},
		{"ec2_delete_credential", "SA PA", "SA PA PG PM", "SA PA"},
		{"get_endpoint", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_endpoints", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"create_endpoint", "SA PA", "SA PA", "SA PA"},
		{"update_endpoint", "SA PA", "SA PA", "SA PA"},
		{"delete_endpoint", "SA PA", "SA PA", "SA PA"},
		{"create_endpoint_group", "SA PA", "SA PA", "SA PA"},
		{"list_endpoint_groups", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"get_endpoint_group", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"update_endpoint_group", "SA PA", "SA PA", "SA PA"},
		{"delete_endpoint_group", "SA PA", "SA PA", "SA PA"},
		{"list_projects_associated_with_endpoint_group", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_endpoints_associated_with_endpoint_group", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"get_endpoint_group_in_project", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_endpoint_groups_for_project", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"add_endpoint_group_to_project", "SA PA", "SA PA", "SA PA"},
		{"remove_endpoint_group_from_project", "SA PA", "SA PA", "SA PA"},
		{"check_grant", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA", "SA SR DA PA"},
		{"list_grants", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA", "SA SR DA PA"},
		{"create_grant", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"revoke_grant", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"list_system_grants_for_user", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"check_system_grant_for_user", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"create_system_grant_for_user", "SA PA", "SA PA", "SA PA"},
		{"revoke_system_grant_for_user", "SA PA", "SA PA", "SA PA"},
		{"list_system_grants_for_group", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"check_system_grant_for_group", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"create_system_grant_for_group", "SA PA", "SA PA", "SA PA"},
		{"revoke_system_grant_for_group", "SA PA", "SA PA", "SA PA"},
		{"get_group", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA", "SA SR DA PA"},
		{"list_groups", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA", "SA SR DA PA"},
		{"list_groups_for_user", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"create_group", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"update_group", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"delete_group", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"list_users_in_group", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA", "SA SR DA PA"},
		{"remove_user_from_group", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"check_user_in_group", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA", "SA SR DA PA"},
		{"add_user_to_group", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"create_identity_provider", "SA PA", "SA PA", "SA PA"},
		{"list_identity_providers", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"get_identity_provider", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"update_identity_provider", "SA PA", "SA PA", "SA PA"},
		{"delete_identity_provider", "SA PA", "SA PA", "SA PA"},
		{"get_implied_role", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_implied_roles", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"create_implied_role", "SA PA", "SA PA", "SA PA"},
		{"delete_implied_role", "SA PA", "SA PA", "SA PA"},
		{"list_role_inference_rules", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"check_implied_role", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"get_limit_model", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"get_limit", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"list_limits", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"create_limits", "SA PA", "SA PA", "SA PA"},
		{"update_limit", "SA PA", "SA PA", "SA PA"},
		{"delete_limit", "SA PA", "SA PA", "SA PA"},
		{"create_mapping", "SA PA", "SA PA", "SA PA"},
		{"get_mapping", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_mappings", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"delete_mapping", "SA PA", "SA PA", "SA PA"},
		{"update_mapping", "SA PA", "SA PA", "SA PA"},
		{"get_policy", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_policies", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"create_policy", "SA PA", "SA PA", "SA PA"},
		{"update_policy", "SA PA", "SA PA", "SA PA"},
		{"delete_policy", "SA PA", "SA PA", "SA PA"},
		{"create_policy_association_for_endpoint", "SA PA", "SA PA", "SA PA"},
		{"check_policy_association_for_endpoint", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"delete_policy_association_for_endpoint", "SA PA", "SA PA", "SA PA"},
		{"create_policy_association_for_service", "SA PA", "SA PA", "SA PA"},
		{"check_policy_association_for_service", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"delete_policy_association_for_service", "SA PA", "SA PA", "SA PA"},
		{"create_policy_association_for_region_and_service", "SA PA", "SA PA", "SA PA"},
		{"check_policy_association_for_region_and_service", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"delete_policy_association_for_region_and_service", "SA PA", "SA PA", "SA PA"},
		{"get_policy_for_endpoint", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_endpoints_for_policy", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"get_project", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"list_projects", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA", "SA SR DA PA"},
		{"list_user_projects", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"create_project", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"update_project", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"delete_project", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"list_project_tags", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"get_project_tag", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"update_project_tags", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"create_project_tag", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"delete_project_tags", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"delete_project_tag", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"list_projects_for_endpoint", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"add_endpoint_to_project", "SA PA", "SA PA", "SA PA"},
		{"check_endpoint_in_project", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_endpoints_for_project", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"remove_endpoint_from_project", "SA PA", "SA PA", "SA PA"},
		{"create_protocol", "SA PA", "SA PA", "SA PA"},
		{"update_protocol", "SA PA", "SA PA", "SA PA"},
		{"get_protocol", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_protocols", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"delete_protocol", "SA PA", "SA PA", "SA PA"},
		{"get_region", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"list_regions", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"create_region", "SA PA", "SA PA", "SA PA"},
		{"update_region", "SA PA", "SA PA", "SA PA"},
		{"delete_region", "SA PA", "SA PA", "SA PA"},
		{"get_registered_limit", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"list_registered_limits", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"create_registered_limits", "SA PA", "SA PA", "SA PA"},
		{"update_registered_limit", "SA PA", "SA PA", "SA PA"},
		{"delete_registered_limit", "SA PA", "SA PA", "SA PA"},
		{"list_revoke_events", "SA PA", "SA PA", "SA PA"},
		{"get_role", "SA SR DA DG PA PG", "SA SR DA DG PA PG", "SA SR DA DG PA PG"},
		{"list_roles", "SA SR DA DG PA", "SA SR DA DG PA", "SA SR DA DG PA"},
		{"create_role", "SA PA", "SA PA", "SA PA"},
		{"update_role", "SA PA", "SA PA", "SA PA"},
		{"delete_role", "SA PA", "SA PA", "SA PA"},
		{"get_domain_role", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_domain_roles", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"create_domain_role", "SA PA", "SA PA", "SA PA"},
		{"update_domain_role", "SA PA", "SA PA", "SA PA"},
		{"delete_domain_role", "SA PA", "SA PA", "SA PA"},
		{"list_role_assignments", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA", "SA SR DA PA"},
		{"list_role_assignments_for_tree", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA", "SA SR DA PA"},
		{"s3tokens_validate", "SA DA PA", "SA DA PA", "SA DA PA"},
		{"ec2tokens_validate", "SA DA PA", "SA DA PA", "SA DA PA"},
		{"get_service", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_services", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"create_service", "SA PA", "SA PA", "SA PA"},
		{"update_service", "SA PA", "SA PA", "SA PA"},
		{"delete_service", "SA PA", "SA PA", "SA PA"},
		{"create_service_provider", "SA PA", "SA PA", "SA PA"},
		{"list_service_providers", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"get_service_provider", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"update_service_provider", "SA PA", "SA PA", "SA PA"},
		{"delete_service_provider", "SA PA", "SA PA", "SA PA"},
		{"revocation_list", "SA PA", "SA PA", "SA PA"},
		{"check_token", "SA SR DA PA", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"validate_token", "SA SR DA PA", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"revoke_token", "SA DA PA", "SA SR DA DG DM DR PA PG PM PR", "SA DA PA"},
		{"create_trust", "", "PA PG PM PR", ""},
		{"list_trusts", "SA SR PA", "SA SR PA", "SA SR PA"},
		{"list_trusts_for_trustor", "SA SR PA", "SA SR PA PG PM PR", "SA SR PA"},
		{"list_trusts_for_trustee", "SA SR PA", "SA SR PA PG PM PR", "SA SR PA"},
		{"list_roles_for_trust", "SA SR PA", "SA SR PA PG PM PR", "SA SR PA"},
		{"get_role_for_trust", "SA SR PA", "SA SR PA PG PM PR", "SA SR PA"},
		{"delete_trust", "SA PA", "SA SR PA PG PM PR", "SA PA"},
		{"get_trust", "SA SR PA", "SA SR PA PG PM PR", "SA SR PA"},
		{"get_user", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA PA"},
		{"list_users", "SA SR DA DG DM DR PA", "SA SR DA DG DM DR PA", "SA SR DA PA"},
		{"list_projects_for_user", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"list_domains_for_user", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR", "SA SR DA DG DM DR PA PG PM PR"},
		{"create_user", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"update_user", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"delete_user", "SA DA DG PA", "SA DA DG PA", "SA DA PA"},
		{"revoke_tokens_for_user", "SA DA PA", "SA SR DA DG DM DR PA PG PM PR", "SA DA PA"},
	}

	listed := map[string]bool{}
	for _, tc := range cases {
		listed["identity:"+tc.rule] = true
		t.Run(tc.rule, func(t *testing.T) {
			for i, want := range []string{tc.own, tc.caller, tc.other} {
				allowed := []string{}
				for _, persona := range personas {
					if enforcer.Allowed("identity:"+tc.rule, targets[i].values, personaCredentials(persona)) {
						allowed = append(allowed, persona)
					}
				}
				assert.Equal(t, strings.Fields(want), allowed, targets[i].name)
			}
		})
	}
	for _, rule := range policyRules {
		if strings.HasPrefix(rule.Name, "identity:") {
			assert.True(t, listed[rule.Name], rule.Name)
		}
	}
}
