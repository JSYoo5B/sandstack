package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L179-L185
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/securitygroup.py#L260-L267
func TestGophercloudFiltersLiveSecurityRulePortEndpoints(t *testing.T) {
	f := createPortRangeFilterFixtures(t)
	for _, test := range []struct {
		name string
		opts rules.ListOpts
		want []rules.SecGroupRule
	}{
		{"minimum SSH", rules.ListOpts{PortRangeMin: 22}, []rules.SecGroupRule{f.ssh}},
		{"maximum HTTPS", rules.ListOpts{PortRangeMax: 443}, []rules.SecGroupRule{f.https}},
		{"both endpoints", rules.ListOpts{PortRangeMin: 22, PortRangeMax: 22}, []rules.SecGroupRule{f.ssh}},
		{"ICMP type", rules.ListOpts{PortRangeMin: 8}, []rules.SecGroupRule{f.icmp8}},
		{"valid contradictory endpoints", rules.ListOpts{PortRangeMin: 443, PortRangeMax: 22}, []rules.SecGroupRule{}},
		{"absent minimum", rules.ListOpts{PortRangeMin: 23}, []rules.SecGroupRule{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			pages, err := rules.List(f.client, test.opts).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := rules.ExtractRules(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, test.want, listed)
		})
	}
	status, headers, body := request(t, f.instance, http.MethodGet, securityGroupRulesPath+"?port_range_min=-1", "",
		map[string]string{"X-Auth-Token": f.primaryToken})
	require.Equal(t, http.StatusBadRequest, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"NeutronError":{"type":"SecurityGroupInvalidPortValue","message":"Invalid value for port -1","detail":""}}`, string(body))
	require.NoError(t, rules.Delete(t.Context(), f.client, f.ssh.ID).ExtractErr())
	pages, err := rules.List(f.client, rules.ListOpts{PortRangeMin: 22}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := rules.ExtractRules(pages)
	require.NoError(t, err)
	assert.Empty(t, listed)
	_, err = rules.Get(t.Context(), f.client, f.ssh.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
	want := f.parent
	want.Rules = nil
	for _, rule := range f.parent.Rules {
		if rule.ID != f.ssh.ID {
			want.Rules = append(want.Rules, rule)
		}
	}
	current, err := groups.Get(t.Context(), f.client, f.parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(&want), withoutRevisionState(current))
	for _, rule := range []rules.SecGroupRule{f.https, f.icmp8, f.icmp0, f.unbounded} {
		current, err := rules.Get(t.Context(), f.client, rule.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, &rule, current)
	}
	port, err := ports.Get(t.Context(), f.client, f.port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.port, port)
}

// https://github.com/openstack/neutron-lib/blob/e41f4032161fb41dcef9c751c015592ebe769734/neutron_lib/db/model_query.py#L221-L250
func TestNeutronRulePortFiltersDistinguishZeroFromNullAndValidateAllValues(t *testing.T) {
	f := createPortRangeFilterFixtures(t)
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
	for _, literal := range []string{"22", "+0022", " \t22\n", "2_2", "٢٢"} {
		assert.Equal(t, []rules.SecGroupRule{f.ssh}, read(t, f.primaryToken, url.Values{"port_range_min": {literal}}))
	}
	for _, test := range []struct {
		name  string
		query url.Values
		token string
		want  []rules.SecGroupRule
	}{
		{"zero minimum excludes null", url.Values{"port_range_min": {"0"}}, f.primaryToken, []rules.SecGroupRule{f.icmp0}},
		{"zero maximum excludes null", url.Values{"port_range_max": {"0"}}, f.primaryToken, []rules.SecGroupRule{f.icmp8, f.icmp0}},
		{"ICMP type and code", url.Values{"port_range_min": {"8"}, "port_range_max": {"0"}}, f.primaryToken, []rules.SecGroupRule{f.icmp8}},
		{"minimum OR", url.Values{"port_range_min": {"22", "443"}}, f.primaryToken, []rules.SecGroupRule{f.ssh, f.https}},
		{
			"other selectors AND", url.Values{
				"port_range_min": {"22", "443"}, "port_range_max": {"22"},
				"security_group_id": {f.parent.ID}, "project_id": {f.ssh.ProjectID}, "tenant_id": {f.ssh.ProjectID},
				"description": {f.ssh.Description}, "direction": {"ingress"}, "ethertype": {"IPv4"},
			}, f.primaryToken, []rules.SecGroupRule{f.ssh},
		},
		{"secondary matching port", url.Values{"port_range_min": {"22"}}, f.secondaryToken, []rules.SecGroupRule{f.foreign22}},
		{"foreign owner hidden", url.Values{"port_range_min": {"22"}, "project_id": {f.foreign22.ProjectID}}, f.primaryToken, []rules.SecGroupRule{}},
		{"valid absent value", url.Values{"port_range_max": {"65535"}}, f.primaryToken, []rules.SecGroupRule{}},
	} {
		t.Run(test.name, func(t *testing.T) { assert.ElementsMatch(t, test.want, read(t, test.token, test.query)) })
	}
	for _, key := range []string{"port_range_min", "port_range_max"} {
		for _, invalid := range []string{"-1", "65536", "", "abc", "22.0"} {
			message, err := json.Marshal("Invalid value for port " + invalid)
			require.NoError(t, err)
			expected := `{"NeutronError":{"type":"SecurityGroupInvalidPortValue","message":` + string(message) + `,"detail":""}}`
			for _, values := range [][]string{{invalid}, {"22", invalid}, {invalid, "22"}} {
				status, headers, body := request(t, f.instance, http.MethodGet,
					securityGroupRulesPath+"?"+url.Values{key: values}.Encode(), "", map[string]string{"X-Auth-Token": f.primaryToken})
				require.Equal(t, http.StatusBadRequest, status, "%s", body)
				requireJSON(t, headers)
				assert.JSONEq(t, expected, string(body))
			}
		}
	}
	for _, projection := range []struct {
		rule             rules.SecGroupRule
		minimum, maximum string
	}{
		{f.ssh, "22", "22"}, {f.https, "443", "443"},
		{f.icmp8, "8", "0"}, {f.icmp0, "0", "0"},
		{f.unbounded, "null", "null"}, {f.defaults[0], "null", "null"},
	} {
		status, headers, body := request(t, f.instance, http.MethodGet, securityGroupRulesPath+"/"+projection.rule.ID, "",
			map[string]string{"X-Auth-Token": f.primaryToken})
		require.Equal(t, http.StatusOK, status, "%s", body)
		requireJSON(t, headers)
		var response struct {
			Rule map[string]json.RawMessage `json:"security_group_rule"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		require.Contains(t, response.Rule, "port_range_min")
		require.Contains(t, response.Rule, "port_range_max")
		assert.JSONEq(t, projection.minimum, string(response.Rule["port_range_min"]))
		assert.JSONEq(t, projection.maximum, string(response.Rule["port_range_max"]))
	}
	current, err := groups.Get(t.Context(), f.client, f.parent.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.parent, current)
	port, err := ports.Get(t.Context(), f.client, f.port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, &f.port, port)
}

type portRangeFilterFixtures struct {
	remoteGroupFilterFixtures
	ssh, https, icmp8, icmp0, unbounded, foreign22 rules.SecGroupRule
}

func createPortRangeFilterFixtures(t *testing.T) portRangeFilterFixtures {
	t.Helper()
	f := portRangeFilterFixtures{remoteGroupFilterFixtures: createRemoteGroupFilterFixtures(t)}
	createTCP := func(client *gophercloud.ServiceClient, groupID string, port int) rules.SecGroupRule {
		t.Helper()
		rule, err := rules.Create(t.Context(), client, rules.CreateOpts{
			SecGroupID: groupID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
			Protocol: rules.ProtocolTCP, PortRangeMin: port, PortRangeMax: port,
			Description: "TCP " + strconv.Itoa(port),
		}).Extract()
		require.NoError(t, err)
		return *rule
	}
	f.ssh, f.https = createTCP(f.client, f.parent.ID, 22), createTCP(f.client, f.parent.ID, 443)
	unbounded, err := rules.Create(t.Context(), f.client, rules.CreateOpts{
		SecGroupID: f.parent.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
		Protocol: rules.ProtocolTCP, Description: "unbounded TCP",
	}).Extract()
	require.NoError(t, err)
	f.unbounded = *unbounded
	// SDK int fields omit zero; raw creation keeps ICMP type/code zero explicit.
	createICMP := func(kind int) rules.SecGroupRule {
		t.Helper()
		payload, err := json.Marshal(map[string]any{"security_group_rule": map[string]any{
			"security_group_id": f.parent.ID, "direction": "ingress", "ethertype": "IPv4", "protocol": "icmp",
			"port_range_min": kind, "port_range_max": 0,
		}})
		require.NoError(t, err)
		status, _, body := request(t, f.instance, http.MethodPost, securityGroupRulesPath, string(payload),
			map[string]string{"X-Auth-Token": f.primaryToken})
		require.Equal(t, http.StatusCreated, status, "%s", body)
		var response struct {
			Rule rules.SecGroupRule `json:"security_group_rule"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response.Rule
	}
	f.icmp8, f.icmp0 = createICMP(8), createICMP(0)
	secondary, err := openstack.NewNetworkV2(authenticateSecond(t, f.instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	f.foreign22 = createTCP(secondary, f.foreign.SecGroupID, 22)
	parent, err := groups.Get(t.Context(), f.client, f.parent.ID).Extract()
	require.NoError(t, err)
	f.parent = *parent
	return f
}
