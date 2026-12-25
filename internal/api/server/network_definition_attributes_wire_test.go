package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	routerAttributesPath = networkPath + "/v2.0/routers"
	flavorAttributesPath = networkPath + "/v2.0/flavors"
)

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/converters.py#L45-L58
func TestNeutronOptionalBooleanRefusalWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	const reason = "Invalid input for operation: Failed to convert 'maybe' to boolean: " +
		"Invalid input for operation: 'maybe' cannot be converted to boolean.."

	for _, test := range []struct{ method, path, body string }{
		{http.MethodPost, routerAttributesPath, `{"router":{"ha":"maybe"}}`},
		{http.MethodPost, routerAttributesPath, `{"router":{"enable_default_route_ecmp":"maybe"}}`},
		{http.MethodPost, flavorAttributesPath,
			`{"flavor":{"name":"gold","service_type":"L3_ROUTER_NAT","enabled":"maybe"}}`},
		{http.MethodGet, flavorAttributesPath + "?enabled=maybe", ""},
		{http.MethodGet, networkPath + "/v2.0/service_profiles?enabled=maybe", ""},
		{http.MethodGet, networkPath + "/v2.0/qos/rule-types?all_rules=maybe", ""},
		{http.MethodGet, securityGroupRulesPath + "?belongs_to_default_sg=maybe", ""},
	} {
		status, body := networkPolicySend(t, instance, test.method, test.path, test.body, admin)

		assert.Equal(t, http.StatusBadRequest, status, "%s %s", test.path, test.body)
		assert.JSONEq(t, neutronErrorBody("InvalidInput", reason), string(body), "%s %s", test.path, test.body)
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/securitygroup.py#L288-L296
func TestNeutronPortSecurityGroupsRefusalWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	port := createPolicyNetworkResource(t, instance, portsPath,
		`{"port":{"network_id":"`+fixtureNetworkID+`"}}`, admin)
	const group = "11111111-1111-4111-8111-111111111111"

	for value, reason := range map[string]string{
		`"default"`:                         "'default' is not a list",
		`["default"]`:                       "'default' is not a valid UUID",
		`[1]`:                               "'1' is not a valid UUID",
		`["` + group + `","` + group + `"]`: "Duplicate items in the list: '" + group + "'",
	} {
		created, createBody := networkPolicySend(t, instance, http.MethodPost, portsPath,
			`{"port":{"network_id":"`+fixtureNetworkID+`","security_groups":`+value+`}}`, admin)
		updated, updateBody := networkPolicySend(t, instance, http.MethodPut, portsPath+"/"+port,
			`{"port":{"security_groups":`+value+`}}`, admin)

		expected := neutronErrorBody("HTTPBadRequest", "Invalid input for security_groups. Reason: "+reason+".")
		assert.Equal(t, http.StatusBadRequest, created, value)
		assert.JSONEq(t, expected, string(createBody), value)
		assert.Equal(t, http.StatusBadRequest, updated, value)
		assert.JSONEq(t, expected, string(updateBody), value)
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L60-L76
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/timestamp.py#L25-L32
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/expose_port_forwarding_in_fip.py#L31-L40
func TestNeutronReadOnlyExtensionAttributesWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for _, test := range []struct{ path, resource, base, attribute string }{
		{networksPath, "network", ``, "not-tags"},
		{portsPath, "port", `"network_id":"` + fixtureNetworkID + `",`, "ip_allocation"},
		{portsPath, "port", `"network_id":"` + fixtureNetworkID + `",`, "trunk_details"},
		{floatingIPsPath, "floatingip", `"floating_network_id":"` + externalNetworkID + `",`, "port_forwardings"},
		{subnetPoolsPath, "subnetpool", `"name":"pool","prefixes":["10.8.0.0/16"],`, "tags"},
		{networkPath + "/v2.0/segments", "segment",
			`"network_id":"` + fixtureNetworkID + `","network_type":"geneve",`, "created_at"},
		{networkPath + "/v2.0/trunks", "trunk", `"port_id":"` + fixtureNetworkID + `",`, "not-tags"},
		{networkPath + "/v2.0/qos/policies", "policy", ``, "not-tags"},
	} {
		status, body := networkPolicySend(t, instance, http.MethodPost, test.path,
			`{"`+test.resource+`":{`+test.base+`"`+test.attribute+`":[]}}`, admin)
		updated, updateBody := networkPolicySend(t, instance, http.MethodPut, test.path+"/missing",
			`{"`+test.resource+`":{"`+test.attribute+`":[]}}`, admin)

		assert.Equal(t, http.StatusBadRequest, status, test.attribute)
		assert.JSONEq(t, neutronErrorBody("HTTPBadRequest",
			"Attribute '"+test.attribute+"' not allowed in POST"), string(body), test.attribute)
		assert.Equal(t, http.StatusBadRequest, updated, test.attribute)
		assert.JSONEq(t, neutronErrorBody("HTTPBadRequest",
			"Cannot update read-only attribute "+test.attribute), string(updateBody), test.attribute)
	}
}

// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/validators/__init__.py#L867-L901
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/converters.py#L183-L202
func TestNeutronSubnetListAttributesWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, admin)
	create := func(attribute string) (int, string) {
		status, body := networkPolicySend(t, instance, http.MethodPost, subnetsPath,
			`{"subnet":{"network_id":"`+network+`","ip_version":4,"cidr":"10.73.0.0/24",`+attribute+`}}`, admin)
		return status, string(body)
	}

	for _, test := range []struct{ attribute, message string }{
		{`"dns_nameservers":"dns"`,
			"Invalid input for dns_nameservers. Reason: 'd' is not a valid nameserver. 'd' is not a valid IP address."},
		{`"dns_nameservers":{"dns":1}`,
			"Invalid input for dns_nameservers. Reason: 'dns' is not a valid nameserver. 'dns' is not a valid IP address."},
		{`"ipv6_ra_mode":true`, "Invalid input for ipv6_ra_mode. Reason: True is not in valid_values."},
		{`"ipv6_address_mode":["slaac"]`,
			"Invalid input for ipv6_address_mode. Reason: ['slaac'] is not in valid_values."},
	} {
		status, body := create(test.attribute)

		assert.Equal(t, http.StatusBadRequest, status, test.attribute)
		assert.JSONEq(t, neutronErrorBody("HTTPBadRequest", test.message), body, test.attribute)
	}
	status, body := create(`"dns_nameservers":"","allocation_pools":{}`)
	require.Equal(t, http.StatusCreated, status, body)
	assert.Contains(t, body, `"dns_nameservers":[]`)
	assert.Contains(t, body, `"start":"10.73.0.2"`)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/security_groups_default_rules.py#L60-L137
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/api_common.py#L102-L123
func TestDefaultSecurityGroupRuleFilterConversionWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	rule := createPolicyNetworkResource(t, instance, defaultRulesPath, `{"default_security_group_rule":{
		"direction":"ingress","protocol":"tcp","used_in_default_sg":false,"used_in_non_default_sg":false}}`, admin)
	list := func(query url.Values) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodGet, defaultRulesPath+"?"+query.Encode(), "", admin)
	}

	for _, query := range []url.Values{
		{"protocol": {"TCP"}},
		{"protocol": {"tcp"}, "ethertype": {"ipv4"}},
	} {
		status, body := list(query)
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Equal(t, []string{rule}, listedIDs(t, body, "default_security_group_rules"), query.Encode())
	}

	const etherType = "Security group rule for ethertype 'arp' not supported. Allowed values are ['IPv4', 'IPv6']."
	for _, test := range []struct{ path, kind, message string }{
		{defaultRulesPath + "?ethertype=arp", "SecurityGroupRuleInvalidEtherType", etherType},
		{securityGroupRulesPath + "?ethertype=arp", "SecurityGroupRuleInvalidEtherType", etherType},
		{defaultRulesPath + "?used_in_default_sg=maybe", "InvalidInput",
			"Invalid input for operation: 'maybe' cannot be converted to boolean."},
	} {
		status, body := networkPolicySend(t, instance, http.MethodGet, test.path, "", admin)
		assert.Equal(t, http.StatusBadRequest, status, test.path)
		assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(body), test.path)
	}
	policies, policyBody := networkPolicySend(t, instance, http.MethodGet,
		networkPath+"/v2.0/qos/policies?rules=x", "", admin)
	assert.Equal(t, http.StatusBadRequest, policies)
	assert.JSONEq(t, neutronErrorBody("InvalidInput",
		"Invalid input for operation: 'rules' is not supported for filtering."), string(policyBody))
	status, body := list(url.Values{"protocol": {"bogus"}})
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
	assert.Contains(t, string(body), "SecurityGroupRuleInvalidProtocol")
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/security_groups_default_rules.py#L145-L187
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/extensions.py#L139-L156
func TestDefaultSecurityGroupRuleHasNoStandardAttributesWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID

	for _, attribute := range []string{"revision_number", "created_at", "updated_at"} {
		body := `{"default_security_group_rule":{"` + attribute + `":1}}`
		created, createBody := networkPolicySend(t, instance, http.MethodPost, defaultRulesPath, body, admin)
		updated, updateBody := networkPolicySend(t, instance, http.MethodPut, defaultRulesPath+"/missing", body, admin)
		listed, listBody := networkPolicySend(t, instance, http.MethodGet, defaultRulesPath+"?"+attribute+"=0", "", admin)

		unknown := neutronErrorBody("HTTPBadRequest", "Unrecognized attribute(s) '"+attribute+"'")
		assert.Equal(t, http.StatusBadRequest, created, attribute)
		assert.JSONEq(t, unknown, string(createBody), attribute)
		assert.Equal(t, http.StatusBadRequest, updated, attribute)
		assert.JSONEq(t, unknown, string(updateBody), attribute)
		assert.Equal(t, http.StatusBadRequest, listed, attribute)
		assert.JSONEq(t, neutronErrorBody("HTTPBadRequest",
			"['"+attribute+"'] is invalid attribute for filtering"), string(listBody), attribute)
	}
}
