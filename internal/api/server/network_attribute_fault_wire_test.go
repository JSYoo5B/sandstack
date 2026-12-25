package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/api/attributes.py#L25-L51
func TestNeutronProjectAndTenantAttributesAreOneValue(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	wire := neutronWire{t: t, call: func(method, path, body string) (int, []byte) {
		status, _, response := request(t, instance, method, path, body, auth)
		return status, response
	}}
	network := wire.createNetwork("owner-network")["id"].(string)
	port := wire.object(http.MethodPost, portsPath, `{"port":{"network_id":"`+network+`"}}`,
		http.StatusCreated, "port")["id"].(string)
	trunk := wire.object(http.MethodPost, networkPath+"/v2.0/trunks", `{"trunk":{"port_id":"`+port+`"}}`,
		http.StatusCreated, "trunk")["id"].(string)
	policy := wire.object(http.MethodPost, qosPoliciesPath, `{"policy":{"name":"owner"}}`,
		http.StatusCreated, "policy")["id"].(string)
	rules := qosPoliciesPath + "/" + policy + "/bandwidth_limit_rules"
	const mismatch = "'project_id' and 'tenant_id' do not match"

	for _, test := range []struct{ method, path, body, message string }{
		{http.MethodPost, rules, `{"bandwidth_limit_rule":{"project_id":"a","tenant_id":"b"}}`, mismatch},
		{
			http.MethodPost, rules, `{"bandwidth_limit_rule":{"project_id":"a"}}`,
			"Unrecognized attribute(s) 'project_id, tenant_id'",
		},
		{
			http.MethodPut, networkPath + "/v2.0/trunks/" + trunk,
			`{"trunk":{"project_id":"a","tenant_id":"b"}}`, mismatch,
		},
		{
			http.MethodPut, networkPath + "/v2.0/trunks/" + trunk, `{"trunk":{"project_id":"a"}}`,
			"Cannot update read-only attribute tenant_id",
		},
		{
			http.MethodPost, addressGroupsPath, `{"address_group":{"addresses":[],"tenant_id":1}}`,
			"Invalid input for project_id. Reason: '1' is not a valid string.",
		},
	} {
		refusal := wire.neutronError(test.method, test.path, test.body, http.StatusBadRequest)
		assert.Equal(t, test.message, refusal["message"], "%s %s", test.path, test.body)
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L729-L742
func TestNeutronBulkItemsAreReadAsPythonIteratesThem(t *testing.T) {
	wire := newNeutronWire(t)
	const invalidObject, invalidData = "Object 'network' contains invalid data", "Body contains invalid data"

	for _, test := range []struct{ body, message string }{
		{`{"networks":"ab"}`, invalidObject},
		{`{"networks":["x"]}`, invalidObject},
		{`{"networks":{"a":1}}`, invalidObject},
		{`{"networks":[[]]}`, invalidObject},
		{`{"networks":["network"]}`, invalidData},
		{`{"networks":[5]}`, invalidData},
		{`{"networks":[null]}`, invalidData},
		{`{"networks":5}`, invalidData},
		{`{"networks":""}`, "Resources required"},
	} {
		refusal := wire.neutronError(http.MethodPost, networksPath, test.body, http.StatusBadRequest)
		assert.Equal(t, test.message, refusal["message"], test.body)
	}
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/api/validators/__init__.py#L143-L175
func TestNeutronPrintsNoProvidedKeysAsAnEmptySet(t *testing.T) {
	wire := newNeutronWire(t)
	network := wire.createNetwork("keys-network")["id"].(string)

	refusal := wire.neutronError(http.MethodPost, subnetsPath,
		`{"subnet":{"network_id":"`+network+`","ip_version":4,"cidr":"10.30.0.0/24","allocation_pools":[{}]}}`,
		http.StatusBadRequest)

	assert.Equal(t, "Invalid input for allocation_pools. Reason: Validation of dictionary's keys failed. "+
		"Expected keys: {'start', 'end'} Provided keys: set().", refusal["message"])
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/api/validators/__init__.py#L1367-L1409
func TestNeutronPortForwardingRangeRefusesPortZeroAsOutOfRange(t *testing.T) {
	wire := newNeutronWire(t)

	refusal := wire.neutronError(http.MethodPost,
		floatingIPsPath+"/"+missingSecurityGroupID+"/port_forwardings",
		`{"port_forwarding":{"internal_port_id":"`+missingSecurityGroupID+`",`+
			`"internal_ip_address":"10.0.0.1","external_port_range":0,"internal_port":22,"protocol":"tcp"}}`,
		http.StatusBadRequest)

	assert.Equal(t, "Invalid input for external_port_range. Reason: "+
		"Invalid port: 0, the port must be in the range [1, 65535].", refusal["message"])
}
