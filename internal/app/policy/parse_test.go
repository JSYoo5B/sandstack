package policy_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/JSYoo5B/sandstack/internal/app/policy"
)

func TestParseBuildsTheOsloPolicyCheckTree(t *testing.T) {
	cases := []struct {
		rule string
		want string
	}{
		{rule: "", want: "@"},
		{rule: "@", want: "@"},
		{rule: "!", want: "!"},
		{rule: "role:admin", want: "role:admin"},
		{rule: "rule:admin_required", want: "rule:admin_required"},
		{rule: "role:admin or is_admin:1", want: "(role:admin or is_admin:1)"},
		{rule: "a:1 and b:2 or c:3", want: "((a:1 and b:2) or c:3)"},
		{rule: "a:1 or b:2 and c:3", want: "(a:1 or (b:2 and c:3))"},
		{rule: "a:1 or b:2 and c:3 and d:4", want: "(a:1 or (b:2 and c:3 and d:4))"},
		{rule: "a:1 or b:2 or c:3", want: "(a:1 or b:2 or c:3)"},
		{rule: "a:1 AND b:2 Or c:3", want: "((a:1 and b:2) or c:3)"},
		{rule: "not a:1 and b:2", want: "(not a:1 and b:2)"},
		{rule: "a:1 and not b:2", want: "(a:1 and not b:2)"},
		{rule: "not (a:1 or b:2)", want: "not (a:1 or b:2)"},
		{rule: "(a:1)", want: "a:1"},
		{rule: "((a:1 or b:2)) and c:3", want: "((a:1 or b:2) and c:3)"},
		{rule: "a:1 or (b:2 and c:3) and d:4", want: "(a:1 or (b:2 and c:3 and d:4))"},
		{rule: " a:1\n\tor  b:2 ", want: "(a:1 or b:2)"},
		{
			rule: "'manager':%(target.role.name)s or 'member':%(target.role.name)s",
			want: "('manager':%(target.role.name)s or 'member':%(target.role.name)s)",
		},
		{
			rule: "(role:reader and domain_id:%(target.project.domain_id)s and not None:%(target.project.domain_id)s)",
			want: "(role:reader and domain_id:%(target.project.domain_id)s and not None:%(target.project.domain_id)s)",
		},
		{rule: "role:compute:admin", want: "role:compute:admin"},
		{rule: "'manager'", want: "!"},
		{rule: "a:1 or 'manager'", want: "!"},
		{rule: "a:1 and", want: "!"},
		{rule: "(a:1", want: "!"},
		{rule: "   ", want: "!"},
		{rule: "bogus", want: "!"},
		{rule: "bogus or a:1", want: "(! or a:1)"},
	}

	for _, tc := range cases {
		t.Run(tc.rule, func(t *testing.T) {
			got := policy.Parse(tc.rule)

			assert.Equal(t, tc.want, got.String())
		})
	}
}
