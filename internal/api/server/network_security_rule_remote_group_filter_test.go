package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L249-L252
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/securitygroups_db.py#L1046-L1083
func TestGophercloudFiltersLiveSecurityRuleRemoteGroups(t *testing.T) {
	f := createRemoteGroupFilterFixtures(t)
	list := func(t *testing.T, peer string, want []rules.SecGroupRule) {
		t.Helper()
		pages, err := rules.List(f.client, rules.ListOpts{RemoteGroupID: peer}).AllPages(t.Context())
		require.NoError(t, err)
		listed, err := rules.ExtractRules(pages)
		require.NoError(t, err)
		assert.ElementsMatch(t, want, listed)
	}
	t.Run("peer A", func(t *testing.T) { list(t, f.peerA.ID, []rules.SecGroupRule{f.a}) })
	t.Run("peer B", func(t *testing.T) { list(t, f.peerB.ID, []rules.SecGroupRule{f.b}) })
	require.NoError(t, rules.Delete(t.Context(), f.client, f.a.ID).ExtractErr())
	t.Run("deleted peer A rule", func(t *testing.T) { list(t, f.peerA.ID, []rules.SecGroupRule{}) })
	t.Run("peer B remains", func(t *testing.T) { list(t, f.peerB.ID, []rules.SecGroupRule{f.b}) })
	_, err := rules.Get(t.Context(), f.client, f.a.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	want := f.parent
	want.Rules = nil
	for _, rule := range f.parent.Rules {
		if rule.ID != f.a.ID {
			want.Rules = append(want.Rules, rule)
		}
	}
	current, err := groups.Get(t.Context(), f.client, f.parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(current))
	for _, peer := range []groups.SecGroup{f.peerA, f.peerB} {
		current, err := groups.Get(t.Context(), f.client, peer.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &peer, current)
	}
	for _, rule := range []rules.SecGroupRule{f.b, f.prefix, f.noPeer} {
		current, err := rules.Get(t.Context(), f.client, rule.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &rule, current)
	}
	port, err := ports.Get(t.Context(), f.client, f.port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.port, port)
}

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/db/models/securitygroup.py#L73-L76
// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L221-L250
func TestNeutronRemoteGroupFiltersExcludeNullPeersAndKeepLiteralValues(t *testing.T) {
	f := createRemoteGroupFilterFixtures(t)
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
	mixed := []string{f.peerA.ID, f.peerB.ID, f.foreign.RemoteGroupID, f.peerA.ID}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []rules.SecGroupRule
	}{
		{"peer OR", url.Values{"remote_group_id": mixed}, f.primaryToken, []rules.SecGroupRule{f.a, f.b}},
		{
			"other selectors AND", url.Values{
				"remote_group_id": mixed, "security_group_id": {f.parent.ID},
				"project_id": {f.a.ProjectID}, "tenant_id": {f.a.ProjectID},
				"description": {f.a.Description}, "direction": {"ingress"}, "ethertype": {"IPv4"},
			}, f.primaryToken, []rules.SecGroupRule{f.a},
		},
		{"direction mismatch", url.Values{"remote_group_id": {f.peerA.ID}, "direction": {"egress"}}, f.primaryToken, []rules.SecGroupRule{}},
		{"foreign peer", url.Values{"remote_group_id": {f.foreign.RemoteGroupID}}, f.primaryToken, []rules.SecGroupRule{}},
		{"secondary own peer", url.Values{"remote_group_id": mixed}, f.secondaryToken, []rules.SecGroupRule{f.foreign}},
		{"secondary primary peer", url.Values{"remote_group_id": {f.peerA.ID}}, f.secondaryToken, []rules.SecGroupRule{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.ElementsMatch(t, test.want, read(t, test.token, test.query))
		})
	}
	for _, literal := range []string{
		"", missingNetworkMarker, "not-a-uuid", "literal%2F+ group", strings.Repeat("한", 256),
		f.peerA.ID + "," + f.peerB.ID,
	} {
		assert.Empty(t, read(t, f.primaryToken, url.Values{"remote_group_id": {literal}}))
		assert.Equal(t, []rules.SecGroupRule{f.a},
			read(t, f.primaryToken, url.Values{"remote_group_id": {literal, f.peerA.ID}}))
	}
	for _, rule := range append([]rules.SecGroupRule{f.a, f.b, f.prefix, f.noPeer}, f.defaults...) {
		status, headers, body := request(t, f.instance, http.MethodGet, securityGroupRulesPath+"/"+rule.ID, "",
			map[string]string{"X-Auth-Token": f.primaryToken})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var response struct {
			Rule map[string]json.RawMessage `json:"security_group_rule"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		for _, field := range []string{"remote_group_id", "remote_ip_prefix", "normalized_cidr", "remote_address_group_id"} {
			require.Contains(t, response.Rule, field)
		}
		if rule.RemoteGroupID == "" {
			assert.JSONEq(t, "null", string(response.Rule["remote_group_id"]))
		} else {
			encoded, err := json.Marshal(rule.RemoteGroupID)
			require.NoError(t, err)
			assert.JSONEq(t, string(encoded), string(response.Rule["remote_group_id"]))
		}
		if rule.RemoteIPPrefix == "" {
			assert.JSONEq(t, "null", string(response.Rule["remote_ip_prefix"]))
			assert.JSONEq(t, "null", string(response.Rule["normalized_cidr"]))
		} else {
			encoded, err := json.Marshal(rule.RemoteIPPrefix)
			require.NoError(t, err)
			assert.JSONEq(t, string(encoded), string(response.Rule["remote_ip_prefix"]))
			assert.JSONEq(t, string(encoded), string(response.Rule["normalized_cidr"]))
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

type remoteGroupFilterFixtures struct {
	instance                      *httptest.Server
	client                        *gophercloud.ServiceClient
	primaryToken, secondaryToken  string
	parent, peerA, peerB          groups.SecGroup
	a, b, prefix, noPeer, foreign rules.SecGroupRule
	port                          ports.Port
	defaults                      []rules.SecGroupRule
}

func createRemoteGroupFilterFixtures(t *testing.T) remoteGroupFilterFixtures {
	t.Helper()
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	foreignResources := createRouterInterfaceResources(t, second)
	createGroup := func(client *gophercloud.ServiceClient, name string) groups.SecGroup {
		t.Helper()
		group, err := groups.Create(t.Context(), client, groups.CreateOpts{Name: name}).Extract()
		require.NoError(t, err)
		return *group
	}
	parent := createGroup(resources.service, "parent")
	require.Len(t, parent.Rules, 2)
	peerA, peerB := createGroup(resources.service, "peer A"), createGroup(resources.service, "peer B")
	foreignGroup := createGroup(foreignResources.service, "foreign peer")
	createRule := func(client *gophercloud.ServiceClient, groupID, peer, prefix, description string, port int) rules.SecGroupRule {
		t.Helper()
		rule, err := rules.Create(t.Context(), client, rules.CreateOpts{
			SecGroupID: groupID, RemoteGroupID: peer, RemoteIPPrefix: prefix, Description: description,
			Direction: rules.DirIngress, EtherType: rules.EtherType4, Protocol: rules.ProtocolTCP,
			PortRangeMin: port, PortRangeMax: port,
		}).Extract()
		require.NoError(t, err)
		return *rule
	}
	f := remoteGroupFilterFixtures{
		instance: instance, client: resources.service, primaryToken: provider.Token(), secondaryToken: second.Token(),
		peerA: peerA, peerB: peerB, defaults: parent.Rules,
		a:       createRule(resources.service, parent.ID, peerA.ID, "", "peer%2F+ A", 10000),
		b:       createRule(resources.service, parent.ID, peerB.ID, "", "peer B", 10001),
		prefix:  createRule(resources.service, parent.ID, "", "192.0.2.0/24", "IP prefix", 10002),
		noPeer:  createRule(resources.service, parent.ID, "", "", "no peer", 10003),
		foreign: createRule(foreignResources.service, foreignGroup.ID, foreignGroup.ID, "", "foreign", 10000),
	}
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
