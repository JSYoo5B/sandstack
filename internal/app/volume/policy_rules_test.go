package volume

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
	CinderCommit string `json:"cinder_commit"`
	Rules        []struct {
		Name       string   `json:"name"`
		CheckStr   string   `json:"check_str"`
		ScopeTypes []string `json:"scope_types"`
		Source     string   `json:"source"`
	} `json:"rules"`
}

func TestPolicyRulesMatchUpstreamCinderDefaults(t *testing.T) {
	raw, err := os.ReadFile("testdata/cinder_policy_rules.json")
	require.NoError(t, err)
	var upstream upstreamPolicyRules
	require.NoError(t, json.Unmarshal(raw, &upstream))
	require.True(t, strings.Contains(cinderPolicySource, upstream.CinderCommit))
	want := map[string]policy.RuleDefault{}
	for _, rule := range upstream.Rules {
		source, ok := strings.CutPrefix(rule.Source, "cinder/policies/")
		require.True(t, ok, rule.Source)
		require.Empty(t, rule.ScopeTypes, rule.Name)
		want[rule.Name] = policy.RuleDefault{Name: rule.Name, Check: rule.CheckStr, Source: cinderPolicySource + source}
	}

	require.NotEmpty(t, policyRules)
	for _, rule := range policyRules {
		expected, ok := want[rule.Name]
		require.True(t, ok, rule.Name)
		assert.Equal(t, expected, rule, rule.Name)
	}
}

func TestPolicyRulesBuildAStrictEnforcer(t *testing.T) {
	_, err := policy.NewEnforcer(policyRules)

	assert.NoError(t, err)
}
