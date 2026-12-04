package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L188-L195
// https://github.com/netaddr/netaddr/blob/85a7b25304732785ddee31be3a644a77a243a978/netaddr/ip/__init__.py#L879-L932
func TestGophercloudFiltersLiveRemoteIPPrefixesWithoutMaskingHostBits(t *testing.T) {
	f := createRemoteIPFilterFixtures(t)
	list := func(t *testing.T, prefix string, want []rules.SecGroupRule) {
		t.Helper()
		pages, err := rules.List(f.client, rules.ListOpts{RemoteIPPrefix: prefix}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := rules.ExtractRules(pages)
		require.NoError(t, err)
		assert.ElementsMatch(t, want, listed)
	}
	for _, test := range []struct {
		name, prefix string
		want         []rules.SecGroupRule
	}{
		{"host bits exact", "203.0.113.7/24", []rules.SecGroupRule{f.host4}},
		{"masked network differs", "203.0.113.0/24", []rules.SecGroupRule{}},
		{"bare IPv4", "198.51.100.7", []rules.SecGroupRule{f.bare4}},
		{"canonical IPv6", "2001:0DB8:0:0:0:0:0:7/64", []rules.SecGroupRule{f.host6}},
		{"bare IPv6", "2001:db8::9", []rules.SecGroupRule{f.bare6}},
		{"well formed absent", "198.51.100.77/32", []rules.SecGroupRule{}},
	} {
		t.Run(test.name, func(t *testing.T) { list(t, test.prefix, test.want) })
	}
	require.NoError(t, rules.Delete(t.Context(), f.client, f.host4.ID).ExtractErr())
	t.Run("deleted prefix", func(t *testing.T) { list(t, "203.0.113.7/24", []rules.SecGroupRule{}) })
	t.Run("bare prefix remains", func(t *testing.T) { list(t, "198.51.100.7", []rules.SecGroupRule{f.bare4}) })
	_, err := rules.Get(t.Context(), f.client, f.host4.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	want := f.parent
	want.Rules = nil
	for _, rule := range f.parent.Rules {
		if rule.ID != f.host4.ID {
			want.Rules = append(want.Rules, rule)
		}
	}
	current, err := groups.Get(t.Context(), f.client, f.parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(current))
	port, err := ports.Get(t.Context(), f.client, f.port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.port, port)
}

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/objects/securitygroup.py#L200-L207
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/exceptions/__init__.py#L683-L684
func TestNeutronRemoteIPPrefixFiltersConvertQueriesAndExcludeNullPeers(t *testing.T) {
	f := createRemoteIPFilterFixtures(t)
	read := func(t *testing.T, token string, values url.Values) []rules.SecGroupRule {
		t.Helper()
		status, headers, body := request(t, f.instance, http.MethodGet, securityGroupRulesPath+"?"+values.Encode(), "",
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
	for _, literal := range []string{
		"203.0.113.7/+024", "203.0.113.7/024", "203.0.113.7/ \t24\n",
		"203.0.113.7/2_4", "203.0.113.7/٢٤",
	} {
		assert.Equal(t, []rules.SecGroupRule{f.host4},
			read(t, f.primaryToken, url.Values{"remote_ip_prefix": {literal}}))
	}
	mixed := []string{"203.0.113.7/24", "198.51.100.7", "2001:0DB8::7/064"}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []rules.SecGroupRule
	}{
		{"prefix OR", url.Values{"remote_ip_prefix": mixed}, f.primaryToken, []rules.SecGroupRule{f.host4, f.bare4, f.host6}},
		{
			"other selectors AND", url.Values{
				"remote_ip_prefix": mixed, "security_group_id": {f.parent.ID},
				"project_id": {f.host4.ProjectID}, "tenant_id": {f.host4.ProjectID},
				"description": {f.host4.Description}, "direction": {"ingress"}, "ethertype": {"IPv4"},
			}, f.primaryToken, []rules.SecGroupRule{f.host4},
		},
		{"secondary matching prefix", url.Values{"remote_ip_prefix": mixed}, f.secondaryToken, []rules.SecGroupRule{f.foreignPrefix}},
		{"foreign owner hidden", url.Values{"remote_ip_prefix": mixed, "project_id": {f.foreignPrefix.ProjectID}}, f.primaryToken, []rules.SecGroupRule{}},
		{"empty excludes null", url.Values{"remote_ip_prefix": {""}}, f.primaryToken, []rules.SecGroupRule{}},
		{"empty OR prefix", url.Values{"remote_ip_prefix": {"", "203.0.113.7/24"}}, f.primaryToken, []rules.SecGroupRule{f.host4}},
	} {
		t.Run(test.name, func(t *testing.T) { assert.ElementsMatch(t, test.want, read(t, test.token, test.query)) })
	}
	for _, invalid := range []string{"not-an-address", "203.0.113.7/33", "2001:db8::7/129", "203.0.113.7/abc", "203.0.113.7/4.0"} {
		message, err := json.Marshal("Invalid CIDR " + invalid + " given as IP prefix.")
		require.NoError(t, err)
		expected := `{"NeutronError":{"type":"InvalidCIDR","message":` + string(message) + `,"detail":""}}`
		for _, values := range [][]string{{invalid}, {"203.0.113.7/24", invalid}, {invalid, "203.0.113.7/24"}} {
			status, headers, body := request(t, f.instance, http.MethodGet,
				securityGroupRulesPath+"?"+url.Values{"remote_ip_prefix": values}.Encode(), "",
				map[string]string{"X-Auth-Token": f.primaryToken})
			require.Equal(t, http.StatusBadRequest, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, expected, string(body))
		}
	}
	for _, projection := range []struct {
		rule               rules.SecGroupRule
		prefix, normalized string
	}{
		{f.host4, "203.0.113.7/24", "203.0.113.0/24"},
		{f.bare4, "198.51.100.7/32", "198.51.100.7/32"},
		{f.host6, "2001:db8::7/64", "2001:db8::/64"},
		{f.bare6, "2001:db8::9/128", "2001:db8::9/128"},
		{f.noPeer, "", ""}, {f.a, "", ""},
	} {
		status, headers, body := request(t, f.instance, http.MethodGet, securityGroupRulesPath+"/"+projection.rule.ID, "",
			map[string]string{"X-Auth-Token": f.primaryToken})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var response struct {
			Rule map[string]json.RawMessage `json:"security_group_rule"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		for key, value := range map[string]string{"remote_ip_prefix": projection.prefix, "normalized_cidr": projection.normalized} {
			require.Contains(t, response.Rule, key)
			if value == "" {
				assert.JSONEq(t, "null", string(response.Rule[key]))
			} else {
				encoded, err := json.Marshal(value)
				require.NoError(t, err)
				assert.JSONEq(t, string(encoded), string(response.Rule[key]))
			}
		}
		require.Contains(t, response.Rule, "remote_group_id")
		require.Contains(t, response.Rule, "remote_address_group_id")
		if projection.rule.RemoteGroupID == "" {
			assert.JSONEq(t, "null", string(response.Rule["remote_group_id"]))
		} else {
			encoded, err := json.Marshal(projection.rule.RemoteGroupID)
			require.NoError(t, err)
			assert.JSONEq(t, string(encoded), string(response.Rule["remote_group_id"]))
		}
		assert.JSONEq(t, "null", string(response.Rule["remote_address_group_id"]))
	}
	current, err := groups.Get(t.Context(), f.client, f.parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.parent, current)
	port, err := ports.Get(t.Context(), f.client, f.port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.port, port)
}

type remoteIPFilterFixtures struct {
	remoteGroupFilterFixtures
	host4, bare4, host6, bare6, foreignPrefix rules.SecGroupRule
}

func createRemoteIPFilterFixtures(t *testing.T) remoteIPFilterFixtures {
	t.Helper()
	f := remoteIPFilterFixtures{remoteGroupFilterFixtures: createRemoteGroupFilterFixtures(t)}
	create := func(client *gophercloud.ServiceClient, groupID, prefix string, family rules.RuleEtherType, port int) rules.SecGroupRule {
		t.Helper()
		rule, err := rules.Create(t.Context(), client, rules.CreateOpts{
			SecGroupID: groupID, RemoteIPPrefix: prefix, Description: "prefix " + prefix,
			Direction: rules.DirIngress, EtherType: family, Protocol: rules.ProtocolTCP,
			PortRangeMin: port, PortRangeMax: port,
		}).Extract()
		require.NoError(t, err)
		return *rule
	}
	f.host4 = create(f.client, f.parent.ID, "203.0.113.7/24", rules.EtherType4, 11000)
	f.bare4 = create(f.client, f.parent.ID, "198.51.100.7", rules.EtherType4, 11001)
	f.host6 = create(f.client, f.parent.ID, "2001:db8::7/64", rules.EtherType6, 11002)
	f.bare6 = create(f.client, f.parent.ID, "2001:db8::9", rules.EtherType6, 11003)
	secondary, err := openstack.NewNetworkV2(authenticateSecond(t, f.instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	f.foreignPrefix = create(secondary, f.foreign.SecGroupID, "203.0.113.7/24", rules.EtherType4, 11000)
	parent, err := groups.Get(t.Context(), f.client, f.parent.ID).Extract()
	require.NoError(t, err)
	f.parent = *parent
	return f
}
