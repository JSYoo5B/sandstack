package policy_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

// https://github.com/openstack/oslo.policy/blob/6.0.1/oslo_policy/_checks.py
func TestRoleChecksUsePythonUnicodeLowercase(t *testing.T) {
	tests := []struct {
		name    string
		match   string
		role    string
		allowed bool
	}{
		{"ASCII uppercase", "admin", "ADMIN", true},
		{"dotted I cannot grant admin", "admin", "ADMİN", false},
		{"dotted I in rule cannot match admin", "ADMİN", "admin", false},
		{"long s is not case folding", "service", "ſervice", false},
		{"dotted I expansion", "i\u0307", "İ", true},
		{"contextual final sigma in role", "ος", "ΟΣ", true},
		{"contextual final sigma in rule", "ΟΣ", "ος", true},
		{"medial sigma stays distinct", "οσ", "ΟΣ", false},
		{"Unicode 16 mapping", "\u0264", "\uA7CB", true},
		{"Unicode 17 mapping is excluded", "\uA7CF", "\uA7CE", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			enforcer, err := policy.NewEnforcer([]policy.RuleDefault{{Name: "test", Check: "role:" + test.match}})
			require.NoError(t, err)

			allowed := enforcer.Allowed("test", nil, map[string]any{"roles": []string{test.role}})

			assert.Equal(t, test.allowed, allowed)
		})
	}
}

func TestChecksFollowOsloPolicySemantics(t *testing.T) {
	member := map[string]any{
		"user_id":    "u1",
		"project_id": "p1",
		"domain_id":  nil,
		"roles":      []string{"Member", "reader"},
		"token": map[string]any{
			"project": map[string]any{"domain": map[string]any{"id": "d1"}},
			"roles": []any{
				map[string]any{"id": "r1", "name": "member"},
				map[string]any{"id": "r2", "name": "reader"},
			},
		},
	}
	cases := []struct {
		name   string
		rule   string
		target policy.Target
		creds  map[string]any
		want   bool
	}{
		{name: "true check", rule: "@", want: true},
		{name: "false check", rule: "!", want: false},
		{name: "empty rule allows", rule: "", want: true},
		{name: "role matches case-insensitively", rule: "role:member", creds: member, want: true},
		{name: "role missing", rule: "role:admin", creds: member, want: false},
		{name: "role without roles in creds", rule: "role:member", creds: map[string]any{}, want: false},
		{
			name:   "role interpolates the target",
			rule:   "role:%(target.role.name)s",
			target: policy.Target{"target.role.name": "READER"},
			creds:  member,
			want:   true,
		},
		{name: "role with missing target key", rule: "role:%(target.role.name)s", creds: member, want: false},
		{
			name:   "creds key matches target",
			rule:   "user_id:%(target.user.id)s",
			target: policy.Target{"target.user.id": "u1"},
			creds:  member,
			want:   true,
		},
		{
			name:   "creds key differs from target",
			rule:   "user_id:%(target.user.id)s",
			target: policy.Target{"target.user.id": "u2"},
			creds:  member,
			want:   false,
		},
		{name: "missing target key denies", rule: "user_id:%(target.user.id)s", creds: member, want: false},
		{name: "missing creds key denies", rule: "trust_id:t1", creds: member, want: false},
		{name: "plain literal match", rule: "project_id:p1", creds: member, want: true},
		{
			name:   "nested creds path",
			rule:   "token.project.domain.id:%(target.domain.id)s",
			target: policy.Target{"target.domain.id": "d1"},
			creds:  member,
			want:   true,
		},
		{name: "list in creds path matches any element", rule: "token.roles.name:reader", creds: member, want: true},
		{name: "list in creds path without match", rule: "token.roles.name:admin", creds: member, want: false},
		{name: "list leaf matches any element", rule: "roles:reader", creds: member, want: true},
		{name: "path through a scalar denies", rule: "user_id.x:u1", creds: member, want: false},
		{
			name:   "None creds value equals None target value",
			rule:   "domain_id:%(target.project.domain_id)s",
			target: policy.Target{"target.project.domain_id": nil},
			creds:  member,
			want:   true,
		},
		{
			name:   "not None guards a None target",
			rule:   "domain_id:%(target.project.domain_id)s and not None:%(target.project.domain_id)s",
			target: policy.Target{"target.project.domain_id": nil},
			creds:  member,
			want:   false,
		},
		{
			name:  "not None with a missing target key",
			rule:  "not None:%(target.project.domain_id)s",
			creds: member,
			want:  true,
		},
		{
			name:   "quoted literal matches the target",
			rule:   "'manager':%(target.role.name)s or 'member':%(target.role.name)s",
			target: policy.Target{"target.role.name": "member"},
			want:   true,
		},
		{
			name:   "quoted literal is case-sensitive",
			rule:   "'manager':%(target.role.name)s",
			target: policy.Target{"target.role.name": "Manager"},
			want:   false,
		},
		{
			name:   "double-quoted literal",
			rule:   `"manager":%(target.role.name)s`,
			target: policy.Target{"target.role.name": "manager"},
			want:   true,
		},
		{
			name:   "boolean literal against a boolean target",
			rule:   "True:%(target.user.enabled)s",
			target: policy.Target{"target.user.enabled": true},
			want:   true,
		},
		{
			name:   "integer literal against an integer target",
			rule:   "1:%(target.count)s",
			target: policy.Target{"target.count": 1},
			want:   true,
		},
		{name: "is_admin:1 without is_admin", rule: "is_admin:1", creds: member, want: false},
		{name: "is_admin:1 with a boolean", rule: "is_admin:1", creds: map[string]any{"is_admin": true}, want: false},
		{name: "is_admin:1 with an integer", rule: "is_admin:1", creds: map[string]any{"is_admin": 1}, want: true},
		{name: "is_admin:True with a boolean", rule: "is_admin:True", creds: map[string]any{"is_admin": true}, want: true},
		{name: "system scope", rule: "role:reader and system_scope:all", creds: map[string]any{"roles": []string{"reader"}, "system_scope": "all"}, want: true},
		{name: "system scope missing", rule: "role:reader and system_scope:all", creds: member, want: false},
		{name: "percent escape", rule: "user_id:%%u1", creds: map[string]any{"user_id": "%u1"}, want: true},
		{name: "unsupported conversion denies", rule: "user_id:%(target.user.id)d", target: policy.Target{"target.user.id": "u1"}, creds: member, want: false},
		{name: "or short-circuits to allow", rule: "role:admin or role:member", creds: member, want: true},
		{name: "and requires every check", rule: "role:member and role:admin", creds: member, want: false},
		{name: "not inverts", rule: "not role:admin", creds: member, want: true},
		{name: "unparsable rule denies", rule: "role:member or 'manager'", creds: member, want: false},
		{name: "external check denies", rule: "http://example.com/%(target.x)s", target: policy.Target{"target.x": "y"}, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			enforcer, err := policy.NewEnforcer([]policy.RuleDefault{{Name: "test", Check: tc.rule}})
			require.NoError(t, err)

			allowed := enforcer.Allowed("test", tc.target, tc.creds)

			assert.Equal(t, tc.want, allowed)
		})
	}
}

func TestRuleChecksResolveNamedRules(t *testing.T) {
	enforcer, err := policy.NewEnforcer([]policy.RuleDefault{
		{Name: "admin_required", Check: "role:admin or is_admin:1"},
		{Name: "owner", Check: "user_id:%(user_id)s"},
		{Name: "admin_or_owner", Check: "rule:admin_required or rule:owner"},
	})
	require.NoError(t, err)
	owner := map[string]any{"user_id": "u1", "roles": []string{"member"}}
	admin := map[string]any{"user_id": "u2", "roles": []string{"admin"}}
	target := policy.Target{"user_id": "u1"}

	ownerAllowed := enforcer.Allowed("admin_or_owner", target, owner)
	adminAllowed := enforcer.Allowed("admin_or_owner", target, admin)
	otherAllowed := enforcer.Allowed("admin_or_owner", policy.Target{"user_id": "u3"}, owner)

	assert.True(t, ownerAllowed)
	assert.True(t, adminAllowed)
	assert.False(t, otherAllowed)
}
