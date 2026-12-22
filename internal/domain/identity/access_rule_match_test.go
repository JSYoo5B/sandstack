package identity

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAccessRulesAllowMatchesPathPatterns(t *testing.T) {
	cases := []struct {
		pattern, path string
		allowed       bool
	}{
		{"/v2.1/servers", "/v2.1/servers", true},
		{"/v2.1/servers", "/v2.1/servers/", false},
		{"/v2.1/servers", "/v2x1/servers", false},
		{"/v2.1/servers/*", "/v2.1/servers/one", true},
		{"/v2.1/servers/*", "/v2.1/servers/", false},
		{"/v2.1/servers/*", "/v2.1/servers/one/ips", false},
		{"/v2.1/servers/{server_id}/ips", "/v2.1/servers/one/ips", true},
		{"/v2.1/**", "/v2.1/servers/one/ips", true},
		{"/v2.1/**", "/v2.1/", true},
		{"/**/ips", "/v2.1/servers/one/ips", true},
		{"/v2.1/***", "/v2.1/servers", true},
		{"/v2.1/servers}", "/v2.1/servers", true},
		{"/v2.1/(servers|flavors)", "/v2.1/servers", false},
	}
	for _, c := range cases {
		rules := []AccessRule{{Service: "compute", Method: "GET", Path: c.pattern}}

		allowed := AccessRulesAllow(rules, "compute", "GET", c.path)

		assert.Equal(t, c.allowed, allowed, "%s %s", c.pattern, c.path)
	}
}

func TestAccessRulesAllowNeedsServiceMethodAndBudget(t *testing.T) {
	rules := []AccessRule{{Service: "compute", Method: "GET", Path: "/**"}}
	expensive := AccessRule{Service: "compute", Method: "GET", Path: "/" + strings.Repeat("*a", 100)}
	long := "/" + strings.Repeat("a", 20000)

	assert.False(t, AccessRulesAllow(rules, "image", "GET", "/v2"))
	assert.False(t, AccessRulesAllow(rules, "compute", "HEAD", "/v2"))
	assert.False(t, AccessRulesAllow(nil, "compute", "GET", "/v2"))
	assert.False(t, AccessRulesAllow(append([]AccessRule{expensive}, rules...), "compute", "GET", long))
}
