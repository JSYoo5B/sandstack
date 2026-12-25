package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/securitygroups_db.py#L415-L437
func TestGophercloudCreatesBulkSecurityGroupRulesForServer(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	ctx := t.Context()
	group, err := groups.Create(ctx, clients.network, groups.CreateOpts{Name: "bulk-web"}).Extract()
	require.NoError(t, err)
	options := []rules.CreateOpts{
		{
			SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
			Protocol: rules.ProtocolTCP, PortRangeMin: 22, PortRangeMax: 22, RemoteIPPrefix: "192.0.2.0/24",
		},
		{
			SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
			Protocol: rules.ProtocolTCP, PortRangeMin: 443, PortRangeMax: 443, RemoteIPPrefix: "192.0.2.0/24",
		},
	}

	created, err := rules.CreateBulk(ctx, clients.network, options).Extract()

	require.NoError(t, err)
	require.Len(t, created, 2)
	assert.NotEqual(t, created[0].ID, created[1].ID)
	for i, rule := range created {
		assert.Equal(t, group.ID, rule.SecGroupID)
		assert.Equal(t, group.ProjectID, rule.ProjectID)
		assert.Equal(t, options[i].PortRangeMin, rule.PortRangeMin)
		assert.Equal(t, options[i].PortRangeMax, rule.PortRangeMax)
		assert.Equal(t, "tcp", rule.Protocol)
		shown, err := rules.Get(ctx, clients.network, rule.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, rule, *shown)
	}
	pages, err := rules.List(clients.network, rules.ListOpts{SecGroupID: group.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := rules.ExtractRules(pages)
	require.NoError(t, err)
	expected := append(append([]rules.SecGroupRule{}, group.Rules...), created...)
	assert.ElementsMatch(t, expected, listed)
	shownGroup, err := groups.Get(ctx, clients.network, group.ID).Extract()
	require.NoError(t, err)
	assert.ElementsMatch(t, expected, shownGroup.Rules)
	_, err = subnets.Create(ctx, clients.network, subnets.CreateOpts{
		NetworkID: fixtureNetworkID, CIDR: "10.91.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	server, err := servers.Create(ctx, clients.compute, servers.CreateOpts{
		Name: "bulk-rule-consumer", ImageRef: fixtureImageID, FlavorRef: "1", SecurityGroups: []string{group.Name},
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, server.ID, "ACTIVE")
	ports := serverPorts(t, clients.network, server.ID)
	require.Len(t, ports, 1)
	assert.Equal(t, []string{group.ID}, ports[0].SecurityGroups)
	require.NoError(t, servers.Delete(ctx, clients.compute, server.ID).ExtractErr())
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/api/v2/base.py#L723-L742
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/securitygroups_db.py#L840-L854
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/securitygroups_db.py#L995-L1014
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/extensions/securitygroup.py#L94-L126
func TestNeutronBulkSecurityGroupRulesAreAtomic(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	provider, second := authenticate(t, instance), authenticateSecond(t, instance)
	endpoint := gophercloud.EndpointOpts{Region: "RegionOne", Availability: gophercloud.AvailabilityPublic}
	client, err := openstack.NewNetworkV2(provider, endpoint)
	require.NoError(t, err)
	foreignClient, err := openstack.NewNetworkV2(second, endpoint)
	require.NoError(t, err)
	ctx := t.Context()
	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "atomic-main"}).Extract()
	require.NoError(t, err)
	other, err := groups.Create(ctx, client, groups.CreateOpts{Name: "atomic-other"}).Extract()
	require.NoError(t, err)
	foreign, err := groups.Create(ctx, foreignClient, groups.CreateOpts{Name: "atomic-foreign"}).Extract()
	require.NoError(t, err)
	existing, err := rules.Create(ctx, client, rules.CreateOpts{
		SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
		Protocol: rules.ProtocolUDP, PortRangeMin: 53, PortRangeMax: 53, RemoteIPPrefix: "192.0.2.0/24",
	}).Extract()
	require.NoError(t, err)
	baseline, err := groups.Get(ctx, client, group.ID).Extract()
	require.NoError(t, err)
	ruleBody := func(groupID, protocol string, port int) string {
		return fmt.Sprintf(`{"security_group_id":%q,"direction":"ingress","ethertype":"IPv4",`+
			`"protocol":%q,"port_range_min":%d,"port_range_max":%d,"remote_ip_prefix":"192.0.2.0/24"}`,
			groupID, protocol, port, port)
	}
	valid := ruleBody(group.ID, "tcp", 10000)
	bulk := func(items ...string) string {
		return `{"security_group_rules":[` + strings.Join(items, ",") + `]}`
	}
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, tc := range []struct {
		name, body, kind, message string
		status                    int
	}{
		{
			name: "empty", body: bulk(),
			kind: "HTTPBadRequest", message: "Resources required", status: http.StatusBadRequest,
		},
		{
			name: "null", body: `{"security_group_rules":null}`,
			kind: "HTTPBadRequest", message: "Resources required", status: http.StatusBadRequest,
		},
		{
			name: "false", body: `{"security_group_rules":false}`,
			kind: "HTTPBadRequest", message: "Resources required", status: http.StatusBadRequest,
		},
		{
			name: "zero", body: `{"security_group_rules":0}`,
			kind: "HTTPBadRequest", message: "Resources required", status: http.StatusBadRequest,
		},
		{
			name: "empty string", body: `{"security_group_rules":""}`,
			kind: "HTTPBadRequest", message: "Resources required", status: http.StatusBadRequest,
		},
		{
			name: "empty object", body: `{"security_group_rules":{}}`,
			kind: "HTTPBadRequest", message: "Resources required", status: http.StatusBadRequest,
		},
		{
			name: "invalid second", body: bulk(valid, ruleBody(group.ID, "tcp", 65536)),
			kind: "SecurityGroupInvalidPortValue", status: http.StatusBadRequest,
		},
		{
			name: "missing group", body: bulk(ruleBody(missingNetworkMarker, "tcp", 22)),
			kind: "SecurityGroupNotFound", message: "Security group " + missingNetworkMarker + " does not exist", status: http.StatusNotFound,
		},
		{
			name: "foreign group", body: bulk(ruleBody(foreign.ID, "tcp", 22)),
			kind: "PolicyNotAuthorized", message: "rule:create_security_group_rule is disallowed by policy", status: http.StatusForbidden,
		},
		{
			name: "mixed groups", body: bulk(valid, ruleBody(other.ID, "tcp", 10001)),
			kind: "SecurityGroupNotSingleGroupRules", message: "Only allowed to update rules for one security profile at a time", status: http.StatusBadRequest,
		},
		{
			name: "mixed projects", body: bulk(valid, fmt.Sprintf(`{"security_group_id":%q,"direction":"ingress",`+
				`"ethertype":"IPv4","protocol":"tcp","port_range_min":10001,"port_range_max":10001,"project_id":%q}`, group.ID, tokenProjectID(t, second))),
			kind: "HTTPBadRequest", status: http.StatusBadRequest,
			message: "Specifying 'project_id' other than the authenticated project in request is not allowed for the current user.",
		},
		{
			name: "duplicate within request", body: bulk(valid, valid),
			kind: "DuplicateSecurityGroupRuleInPost", message: "Duplicate Security Group Rule in POST.", status: http.StatusConflict,
		},
		{
			name: "existing duplicate after new rule", body: bulk(valid, ruleBody(group.ID, "udp", 53)),
			kind: "SecurityGroupRuleExists", message: "Security group rule already exists. Rule id is " + existing.ID + ".", status: http.StatusConflict,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, securityGroupRulesPath, tc.body, auth)

			requireJSON(t, headers)
			assert.Equal(t, tc.status, status, "%s", body)
			assertPortNeutronError(t, body, tc.kind)
			if tc.message != "" {
				assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":%q,"message":%q,"detail":""}}`, tc.kind, tc.message), string(body))
			}
			for _, saved := range []struct {
				client *gophercloud.ServiceClient
				group  *groups.SecGroup
			}{{client, baseline}, {client, other}, {foreignClient, foreign}} {
				current, err := groups.Get(ctx, saved.client, saved.group.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, saved.group, current)
			}
		})
	}
	for _, credentials := range []map[string]string{nil, {"X-Auth-Token": "invalid-token"}} {
		status, _, body := request(t, instance, http.MethodPost, securityGroupRulesPath, bulk(valid), credentials)
		assert.Equal(t, http.StatusUnauthorized, status, "%s", body)
	}
	unscoped, _ := newUnscopedIdentityClient(t, instance.URL+identityPath)
	status, _, body := request(t, instance, http.MethodPost, securityGroupRulesPath, bulk(valid),
		map[string]string{"X-Auth-Token": unscoped.Token()})
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	payload := bulk(ruleBody(group.ID, "tcp", 22), `{"security_group_rule":`+ruleBody(group.ID, "tcp", 443)+`}`)

	status, headers, body := request(t, instance, http.MethodPost, securityGroupRulesPath, payload, auth)

	require.Equal(t, http.StatusCreated, status, "%s", body)
	requireJSON(t, headers)
	var response map[string][]map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &response))
	require.Len(t, response, 1)
	require.Len(t, response["security_group_rules"], 2)
	for i, port := range []int{22, 443} {
		rule := response["security_group_rules"][i]
		assert.JSONEq(t, fmt.Sprintf("%q", group.ID), string(rule["security_group_id"]))
		assert.JSONEq(t, `"tcp"`, string(rule["protocol"]))
		assert.JSONEq(t, fmt.Sprint(port), string(rule["port_range_min"]))
		assert.JSONEq(t, fmt.Sprint(port), string(rule["port_range_max"]))
		assert.JSONEq(t, `"192.0.2.0/24"`, string(rule["normalized_cidr"]))
		assert.JSONEq(t, `false`, string(rule["belongs_to_default_sg"]))
	}
	current, err := groups.Get(ctx, client, group.ID).Extract()
	require.NoError(t, err)
	assert.Len(t, current.Rules, len(baseline.Rules)+2)
}
