package identity

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

type upstreamPolicyRules struct {
	KeystoneCommit string `json:"keystone_commit"`
	Rules          []struct {
		Name       string   `json:"name"`
		CheckStr   string   `json:"check_str"`
		ScopeTypes []string `json:"scope_types"`
		Source     string   `json:"source"`
		Deprecated *struct {
			Name     string `json:"name"`
			CheckStr string `json:"check_str"`
		} `json:"deprecated"`
	} `json:"rules"`
}

func TestPolicyRulesMatchUpstreamKeystoneDefaults(t *testing.T) {
	raw, err := os.ReadFile("testdata/keystone_policy_rules.json")
	require.NoError(t, err)
	var upstream upstreamPolicyRules
	require.NoError(t, json.Unmarshal(raw, &upstream))
	require.True(t, strings.Contains(keystonePolicySource, upstream.KeystoneCommit))
	want := make([]policy.RuleDefault, 0, len(upstream.Rules))
	for _, rule := range upstream.Rules {
		source, ok := strings.CutPrefix(rule.Source, "keystone/common/policies/")
		require.True(t, ok, rule.Source)
		converted := policy.RuleDefault{
			Name:   rule.Name,
			Check:  rule.CheckStr,
			Source: keystonePolicySource + source,
		}
		if len(rule.ScopeTypes) > 0 {
			converted.ScopeTypes = rule.ScopeTypes
		}
		if rule.Deprecated != nil {
			converted.Deprecated = &policy.DeprecatedRule{Name: rule.Deprecated.Name, Check: rule.Deprecated.CheckStr}
		}
		want = append(want, converted)
	}

	require.Equal(t, ruleNames(want), ruleNames(policyRules))
	for i, rule := range want {
		assert.Equal(t, rule, policyRules[i], rule.Name)
	}
}

func ruleNames(rules []policy.RuleDefault) []string {
	names := make([]string, len(rules))
	for i, rule := range rules {
		names[i] = rule.Name
	}
	return names
}

func TestPolicyRulesBuildAnEnforcer(t *testing.T) {
	_, strictErr := policy.NewEnforcer(policyRules)
	_, legacyErr := policy.NewEnforcer(policyRules, policy.WithEnforceNewDefaults(false))

	assert.NoError(t, strictErr)
	assert.NoError(t, legacyErr)
}

func TestKeystoneDefaultPolicyDecisions(t *testing.T) {
	enforcer, err := policy.NewEnforcer(policyRules)
	require.NoError(t, err)
	projectMember := policy.Credentials{
		UserID: "u1", UserDomainID: "default", ProjectID: "p1", ProjectDomainID: "default",
		Roles: []string{"member", "reader"},
	}.Values()
	projectAdmin := policy.Credentials{
		UserID: "admin", UserDomainID: "default", ProjectID: "admin-project", ProjectDomainID: "default",
		Roles: []string{"admin", "manager", "member", "reader"},
	}.Values()
	systemReader := policy.Credentials{UserID: "auditor", SystemScope: "all", Roles: []string{"reader"}}.Values()
	domainReader := policy.Credentials{UserID: "u3", DomainID: "d1", Roles: []string{"reader"}}.Values()
	domainManager := policy.Credentials{UserID: "u4", DomainID: "d1", Roles: []string{"manager", "member", "reader"}}.Values()
	ownProject := policy.FlattenTarget(map[string]any{
		"target": map[string]any{"project": map[string]any{"id": "p1", "domain_id": "default"}},
	})
	domainProject := policy.FlattenTarget(map[string]any{
		"target": map[string]any{"project": map[string]any{"id": "p9", "domain_id": "d1"}},
	})
	otherProject := policy.FlattenTarget(map[string]any{
		"target": map[string]any{"project": map[string]any{"id": "p2", "domain_id": "default"}},
	})
	managerGrant := policy.FlattenTarget(map[string]any{
		"target": map[string]any{
			"role":    map[string]any{"name": "manager"},
			"project": map[string]any{"domain_id": "d1"},
		},
	})
	adminGrant := policy.FlattenTarget(map[string]any{
		"target": map[string]any{
			"role":    map[string]any{"name": "admin"},
			"project": map[string]any{"domain_id": "d1"},
		},
	})
	cases := []struct {
		name   string
		action string
		target policy.Target
		creds  map[string]any
		want   bool
	}{
		{name: "member reads own project", action: "identity:get_project", target: ownProject, creds: projectMember, want: true},
		{name: "member reads other project", action: "identity:get_project", target: otherProject, creds: projectMember, want: false},
		{name: "member lists projects", action: "identity:list_projects", target: policy.Target{}, creds: projectMember, want: false},
		{name: "project admin creates project", action: "identity:create_project", target: otherProject, creds: projectAdmin, want: true},
		{name: "system reader lists users", action: "identity:list_users", target: policy.Target{}, creds: systemReader, want: true},
		{name: "system reader deletes user", action: "identity:delete_user", target: policy.Target{}, creds: systemReader, want: false},
		{name: "domain reader reads domain project", action: "identity:get_project", target: domainProject, creds: domainReader, want: true},
		{name: "domain reader reads other domain project", action: "identity:get_project", target: ownProject, creds: domainReader, want: false},
		{name: "domain manager updates domain project", action: "identity:update_project", target: domainProject, creds: domainManager, want: true},
		{name: "domain token on project-and-system rule", action: "identity:list_access_rules", target: policy.Target{"target.user.id": "u3"}, creds: domainReader, want: false},
		{name: "domain manager grants manager", action: "domain_managed_target_role", target: managerGrant, creds: domainManager, want: true},
		{name: "domain manager grants admin", action: "domain_managed_target_role", target: adminGrant, creds: domainManager, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			allowed := enforcer.Allowed(tc.action, tc.target, tc.creds)

			assert.Equal(t, tc.want, allowed)
		})
	}
}
