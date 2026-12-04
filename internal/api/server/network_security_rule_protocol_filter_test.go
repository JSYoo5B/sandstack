package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L151-L167
func TestGophercloudFiltersStoredRuleProtocolsWithoutCreationAliases(t *testing.T) {
	f := createProtocolFilterFixtures(t)
	nullRules := append(append([]rules.SecGroupRule{}, f.defaults...), f.any)
	for _, test := range []struct {
		name, protocol string
		want           []rules.SecGroupRule
	}{
		{"named TCP", "tcp", []rules.SecGroupRule{f.tcp}},
		{"numeric TCP", "6", []rules.SecGroupRule{f.numeric}},
		{"case insensitive name", "TCP", []rules.SecGroupRule{f.tcp}},
		{"IPv6 stored name", "ipv6-icmp", []rules.SecGroupRule{f.icmp6}},
		{"IPv6 creation alias differs", "icmpv6", []rules.SecGroupRule{}},
		{"any means NULL", "any", nullRules},
		{"uppercase ANY stays literal", "ANY", []rules.SecGroupRule{}},
		{"known unsupported local name", "gre", []rules.SecGroupRule{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := rules.List(f.client, rules.ListOpts{Protocol: test.protocol, SecGroupID: f.parent.ID}).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := rules.ExtractRules(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	require.NoError(t, rules.Delete(t.Context(), f.client, f.tcp.ID).ExtractErr())
	pages, err := rules.List(f.client, rules.ListOpts{Protocol: "tcp", SecGroupID: f.parent.ID}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := rules.ExtractRules(pages)
	require.NoError(t, err)
	assert.Empty(t, listed)
	_, err = rules.Get(t.Context(), f.client, f.tcp.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	want := f.parent
	want.Rules = nil
	for _, rule := range f.parent.Rules {
		if rule.ID != f.tcp.ID {
			want.Rules = append(want.Rules, rule)
		}
	}
	current, err := groups.Get(t.Context(), f.client, f.parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(current))
	for _, rule := range []rules.SecGroupRule{f.numeric, f.icmp6, f.any} {
		current, err := rules.Get(t.Context(), f.client, rule.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &rule, current)
	}
	port, err := ports.Get(t.Context(), f.client, f.port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.port, port)
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L240-L244
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L88-L91
func TestNeutronProtocolFiltersHandleNullNamesNumbersAndProjectVisibility(t *testing.T) {
	f := createProtocolFilterFixtures(t)
	read := func(t *testing.T, token string, query url.Values) []rules.SecGroupRule {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, securityGroupRulesPath+"?"+query.Encode(), "",
			map[string]string{"X-Auth-Token": token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var response struct {
			Rules []rules.SecGroupRule `json:"security_group_rules"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		require.NotNil(t, response.Rules)
		var topLevel map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &topLevel))
		assert.Len(t, topLevel, 1)
		assert.NotContains(t, topLevel, "security_group_rules_links")
		return response.Rules
	}
	nullAndTCP := append(append([]rules.SecGroupRule{}, f.defaults...), f.any, f.tcp)
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []rules.SecGroupRule
	}{
		{
			"NULL or named TCP", url.Values{"protocol": {"any", "tcp"}, "security_group_id": {f.parent.ID}},
			f.primaryToken, nullAndTCP,
		},
		{
			"other selectors AND", url.Values{
				"protocol": {"any", "TCP", "6"}, "security_group_id": {f.parent.ID},
				"project_id": {f.tcp.ProjectID}, "tenant_id": {f.tcp.ProjectID},
				"description": {f.tcp.Description}, "direction": {"ingress"}, "ethertype": {"IPv4"},
			}, f.primaryToken, []rules.SecGroupRule{f.tcp},
		},
		{"secondary named TCP", url.Values{"protocol": {"tcp"}}, f.secondaryToken, []rules.SecGroupRule{f.foreignTCP}},
		{"primary named TCP", url.Values{"protocol": {"tcp"}}, f.primaryToken, []rules.SecGroupRule{f.tcp}},
		{
			"foreign owner hidden", url.Values{"protocol": {"tcp"}, "project_id": {f.foreignTCP.ProjectID}},
			f.primaryToken, []rules.SecGroupRule{},
		},
	} {
		t.Run(test.name, func(t *testing.T) { assert.ElementsMatch(t, test.want, read(t, test.token, test.query)) })
	}
	for _, literal := range []string{"0", "255", "06", "+6", "gre", "ANY", "icmpv6"} {
		assert.Empty(t, read(t, f.primaryToken, url.Values{"protocol": {literal}}), "%q", literal)
	}
	const values = "(None, 'any', 'ah', 'dccp', 'egp', 'esp', 'gre', 'hopopt', 'icmp', 'igmp', 'ip', 'ipip', " +
		"'ipv6-encap', 'ipv6-frag', 'ipv6-icmp', 'icmpv6', 'ipv6-nonxt', 'ipv6-opts', 'ipv6-route', 'ospf', " +
		"'pgm', 'rsvp', 'sctp', 'tcp', 'udp', 'udplite', 'vrrp')"
	for _, invalid := range []string{"", "-1", "256", "unknown-protocol", " tcp "} {
		message, err := json.Marshal("Security group rule protocol " + invalid + " not supported. Only protocol values " +
			values + " and integer representations [0 to 255] are supported.")
		require.NoError(t, err)
		expected := `{"NeutronError":{"type":"SecurityGroupRuleInvalidProtocol","message":` + string(message) + `,"detail":""}}`
		for _, protocols := range [][]string{{invalid}, {"any", invalid}, {invalid, "tcp"}} {
			status, headers, body := request(t, f.instance, http.MethodGet,
				securityGroupRulesPath+"?"+url.Values{"protocol": protocols}.Encode(), "",
				map[string]string{"X-Auth-Token": f.primaryToken})
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, expected, string(body))
		}
	}
	for _, rule := range append([]rules.SecGroupRule{f.tcp, f.numeric, f.icmp6, f.any}, f.defaults...) {
		status, headers, body := request(t, f.instance, http.MethodGet, securityGroupRulesPath+"/"+rule.ID, "",
			map[string]string{"X-Auth-Token": f.primaryToken})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var response struct {
			Rule map[string]json.RawMessage `json:"security_group_rule"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		require.Contains(t, response.Rule, "protocol")
		if rule.Protocol == "" {
			assert.JSONEq(t, "null", string(response.Rule["protocol"]))
		} else {
			encoded, err := json.Marshal(rule.Protocol)
			require.NoError(t, err)
			assert.JSONEq(t, string(encoded), string(response.Rule["protocol"]))
		}
	}
	current, err := groups.Get(t.Context(), f.client, f.parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.parent, current)
	port, err := ports.Get(t.Context(), f.client, f.port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.port, port)
}

type protocolFilterFixtures struct {
	instance                             *httptest.Server
	client                               *gophercloud.ServiceClient
	primaryToken, secondaryToken         string
	parent                               groups.SecGroup
	defaults                             []rules.SecGroupRule
	tcp, numeric, icmp6, any, foreignTCP rules.SecGroupRule
	port                                 ports.Port
}

func createProtocolFilterFixtures(t *testing.T) protocolFilterFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	foreignResources := createRouterInterfaceResources(t, second)
	parent, err := groups.Create(t.Context(), resources.service, groups.CreateOpts{Name: "protocol filters"}).Extract()
	require.NoError(t, err)
	foreignGroup, err := groups.Create(t.Context(), foreignResources.service, groups.CreateOpts{Name: "foreign protocols"}).Extract()
	require.NoError(t, err)
	create := func(client *gophercloud.ServiceClient, groupID string, protocol rules.RuleProtocol, family rules.RuleEtherType, minimum, maximum int) rules.SecGroupRule {
		t.Helper()
		rule, err := rules.Create(t.Context(), client, rules.CreateOpts{
			SecGroupID: groupID, Direction: rules.DirIngress, EtherType: family,
			Protocol: protocol, PortRangeMin: minimum, PortRangeMax: maximum, Description: "protocol " + string(protocol),
		}).Extract()
		require.NoError(t, err)
		return *rule
	}
	f := protocolFilterFixtures{
		instance: instance, client: resources.service, primaryToken: provider.Token(), secondaryToken: second.Token(),
		defaults:   parent.Rules,
		tcp:        create(resources.service, parent.ID, rules.ProtocolTCP, rules.EtherType4, 22, 22),
		numeric:    create(resources.service, parent.ID, "6", rules.EtherType4, 443, 443),
		icmp6:      create(resources.service, parent.ID, "icmpv6", rules.EtherType6, 128, 0),
		any:        create(resources.service, parent.ID, "any", rules.EtherType4, 0, 0),
		foreignTCP: create(foreignResources.service, foreignGroup.ID, rules.ProtocolTCP, rules.EtherType4, 22, 22),
	}
	assert.Equal(t, "tcp", f.tcp.Protocol)
	assert.Equal(t, "6", f.numeric.Protocol)
	assert.Equal(t, "ipv6-icmp", f.icmp6.Protocol)
	assert.Empty(t, f.any.Protocol)
	bound := []string{parent.ID}
	port, err := ports.Create(t.Context(), resources.service, ports.CreateOpts{
		NetworkID: resources.networkID, SecurityGroups: &bound,
	}).Extract()
	require.NoError(t, err)
	current, err := groups.Get(t.Context(), resources.service, parent.ID).Extract()
	require.NoError(t, err)
	f.parent, f.port = *current, *port
	return f
}
