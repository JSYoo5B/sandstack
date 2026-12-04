package policy_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

var scopedRules = []policy.RuleDefault{
	{Name: "admin_required", Check: "role:admin or is_admin:1"},
	{Name: "system_only", Check: "role:reader", ScopeTypes: []string{"system"}},
	{Name: "any_scope", Check: "role:reader", ScopeTypes: []string{"system", "domain", "project"}},
	{
		Name:       "renamed_default",
		Check:      "role:reader and system_scope:all",
		ScopeTypes: []string{"system", "project"},
		Deprecated: &policy.DeprecatedRule{Name: "renamed_default", Check: "rule:admin_required"},
	},
}

func TestEnforceRejectsTokenScopesOutsideScopeTypes(t *testing.T) {
	enforcer, err := policy.NewEnforcer(scopedRules)
	require.NoError(t, err)
	project := policy.Credentials{UserID: "u1", ProjectID: "p1", Roles: []string{"reader"}}.Values()
	domain := policy.Credentials{UserID: "u1", DomainID: "d1", Roles: []string{"reader"}}.Values()
	system := policy.Credentials{UserID: "u1", SystemScope: "all", Roles: []string{"reader"}}.Values()

	projectErr := enforcer.Enforce("system_only", nil, project)
	domainErr := enforcer.Enforce("system_only", nil, domain)
	systemErr := enforcer.Enforce("system_only", nil, system)
	anyErr := enforcer.Enforce("any_scope", nil, domain)

	assert.ErrorIs(t, projectErr, policy.ErrInvalidScope)
	assert.ErrorIs(t, projectErr, policy.ErrForbidden)
	assert.ErrorIs(t, domainErr, policy.ErrInvalidScope)
	assert.NoError(t, systemErr)
	assert.NoError(t, anyErr)
}

func TestEnforceScopeSwitchSkipsScopeTypes(t *testing.T) {
	enforcer, err := policy.NewEnforcer(scopedRules, policy.WithEnforceScope(false))
	require.NoError(t, err)
	project := policy.Credentials{UserID: "u1", ProjectID: "p1", Roles: []string{"reader"}}.Values()

	err = enforcer.Enforce("system_only", nil, project)

	assert.NoError(t, err)
}

func TestEnforceReportsPolicyDenialWithoutScopeError(t *testing.T) {
	enforcer, err := policy.NewEnforcer(scopedRules)
	require.NoError(t, err)
	project := policy.Credentials{UserID: "u1", ProjectID: "p1", Roles: []string{"member"}}.Values()

	denied := enforcer.Enforce("any_scope", nil, project)
	unknown := enforcer.Enforce("identity:unknown", nil, project)

	assert.ErrorIs(t, denied, policy.ErrForbidden)
	assert.NotErrorIs(t, denied, policy.ErrInvalidScope)
	assert.ErrorIs(t, unknown, policy.ErrForbidden)
	var deniedErr *policy.DeniedError
	require.ErrorAs(t, denied, &deniedErr)
	assert.Equal(t, "any_scope", deniedErr.Action)
}

func TestEnforceNewDefaultsSwitchAddsDeprecatedChecks(t *testing.T) {
	strict, err := policy.NewEnforcer(scopedRules)
	require.NoError(t, err)
	legacy, err := policy.NewEnforcer(scopedRules, policy.WithEnforceNewDefaults(false))
	require.NoError(t, err)
	projectAdmin := policy.Credentials{UserID: "u1", ProjectID: "p1", Roles: []string{"admin"}}.Values()
	systemReader := policy.Credentials{UserID: "u2", SystemScope: "all", Roles: []string{"reader"}}.Values()

	strictAdmin := strict.Allowed("renamed_default", nil, projectAdmin)
	legacyAdmin := legacy.Allowed("renamed_default", nil, projectAdmin)
	legacyReader := legacy.Allowed("renamed_default", nil, systemReader)

	assert.False(t, strictAdmin)
	assert.True(t, legacyAdmin)
	assert.True(t, legacyReader)
}

func TestNewEnforcerRejectsBrokenRuleSets(t *testing.T) {
	cases := []struct {
		name  string
		rules []policy.RuleDefault
		want  error
	}{
		{
			name:  "undefined reference",
			rules: []policy.RuleDefault{{Name: "a", Check: "rule:missing or role:admin"}},
			want:  policy.ErrUnknownRule,
		},
		{
			name: "cycle",
			rules: []policy.RuleDefault{
				{Name: "a", Check: "rule:b"},
				{Name: "b", Check: "role:admin and not rule:a"},
			},
			want: policy.ErrRuleCycle,
		},
		{
			name:  "self reference",
			rules: []policy.RuleDefault{{Name: "a", Check: "rule:a"}},
			want:  policy.ErrRuleCycle,
		},
		{
			name:  "duplicate",
			rules: []policy.RuleDefault{{Name: "a", Check: "@"}, {Name: "a", Check: "!"}},
			want:  policy.ErrDuplicateRule,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := policy.NewEnforcer(tc.rules)

			assert.ErrorIs(t, err, tc.want)
		})
	}
}

func TestTokenScopeFollowsCredentialPrecedence(t *testing.T) {
	cases := []struct {
		name  string
		creds policy.Credentials
		want  string
	}{
		{name: "system", creds: policy.Credentials{SystemScope: "all", DomainID: "d1"}, want: policy.ScopeSystem},
		{name: "domain", creds: policy.Credentials{DomainID: "d1"}, want: policy.ScopeDomain},
		{name: "project", creds: policy.Credentials{ProjectID: "p1"}, want: policy.ScopeProject},
		{name: "unscoped", creds: policy.Credentials{UserID: "u1"}, want: policy.ScopeProject},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scope := tc.creds.Scope()

			assert.Equal(t, tc.want, scope)
		})
	}
}

func TestCredentialValuesUseNoneForUnsetFields(t *testing.T) {
	creds := policy.Credentials{
		UserID:    "u1",
		ProjectID: "p1",
		Roles:     []string{"member"},
		Extra:     map[string]any{"token": map[string]any{"user": map[string]any{"id": "u1"}}},
	}

	values := creds.Values()

	assert.Equal(t, map[string]any{
		"user_id":           "u1",
		"user_domain_id":    nil,
		"project_id":        "p1",
		"project_domain_id": nil,
		"domain_id":         nil,
		"system_scope":      nil,
		"roles":             []string{"member"},
		"token":             map[string]any{"user": map[string]any{"id": "u1"}},
	}, values)
}

func TestFlattenTargetJoinsNestedKeysWithDots(t *testing.T) {
	nested := map[string]any{
		"user_id": "u1",
		"target": map[string]any{
			"project": map[string]any{"id": "p1", "domain_id": nil},
			"roles":   []string{"member"},
		},
	}

	flat := policy.FlattenTarget(nested)

	assert.Equal(t, policy.Target{
		"user_id":                  "u1",
		"target.project.id":        "p1",
		"target.project.domain_id": nil,
		"target.roles":             []string{"member"},
	}, flat)
}
