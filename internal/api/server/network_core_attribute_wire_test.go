package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/attributes.py#L148-L237
func TestNeutronCoreAttributeOrderWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	token, project := provider.Token(), tokenProjectID(t, provider)
	networkID := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, token)
	const pools = networkPath + "/v2.0/subnetpools"
	badRequest := "HTTPBadRequest"
	invalidInput := "InvalidInput"
	invalid := func(attribute, reason string) string {
		return "Invalid input for " + attribute + ". Reason: " + reason + "."
	}
	subnet := func(attributes string) string {
		return `{"subnet":{"network_id":"` + networkID + `","ip_version":4,` + attributes + `}}`
	}

	for _, test := range []struct {
		method, path, body, kind, message string
	}{
		{http.MethodPost, networksPath, `{"network":{"tenant_id":"a","project_id":"b","colour":1}}`,
			badRequest, "'project_id' and 'tenant_id' do not match"},
		{http.MethodPost, networksPath, `{"network":{"size":1,"colour":1,"status":"x"}}`,
			badRequest, "Unrecognized attribute(s) 'colour, size'"},
		{http.MethodPost, networksPath, `{"network":{"status":"x","subnets":[],"name":5}}`,
			badRequest, "Attribute 'subnets' not allowed in POST"},
		{http.MethodPost, networksPath, `{"network":{"shared":"maybe","name":5}}`,
			badRequest, invalid("name", "'5' is not a valid string")},
		{http.MethodPost, networksPath, `{"network":{"shared":"maybe"}}`,
			invalidInput, "Invalid input for operation: 'maybe' cannot be converted to boolean."},
		{http.MethodPut, networksPath + "/missing", `{"network":{"project_id":"` + project + `"}}`,
			badRequest, "Cannot update read-only attribute tenant_id"},
		{http.MethodPost, subnetsPath, `{"subnet":{"status":"x"}}`,
			badRequest, "Unrecognized attribute(s) 'status'"},
		{http.MethodPost, subnetsPath, `{"subnet":{"cidr":"x"}}`,
			badRequest, "Failed to parse request. Required attribute 'ip_version' not specified"},
		{http.MethodPost, subnetsPath, `{"subnet":{"ip_version":5,"network_id":"x"}}`,
			badRequest, invalid("ip_version", "5 is not in valid_values")},
		{http.MethodPost, subnetsPath, subnet(`"cidr":"x"`),
			invalidInput, "Invalid input for operation: x is not in a CIDR format."},
		{http.MethodPost, subnetsPath, subnet(`"gateway_ip":"x"`),
			badRequest, invalid("gateway_ip", "'x' is not a valid IP address")},
		{http.MethodPost, subnetsPath, subnet(`"allocation_pools":"x"`),
			invalidInput, "Invalid input for operation: Invalid data format for allocation pools."},
		{http.MethodPost, subnetsPath, subnet(`"allocation_pools":[{"start":"10.0.0.2"}]`),
			badRequest, invalid("allocation_pools", "Validation of dictionary's keys failed. "+
				"Expected keys: {'start', 'end'} Provided keys: {'start'}")},
		{http.MethodPost, subnetsPath, subnet(`"dns_nameservers":["x"]`),
			badRequest, invalid("dns_nameservers", "'x' is not a valid nameserver. 'x' is not a valid IP address")},
		{http.MethodPost, subnetsPath, subnet(`"dns_nameservers":["10.0.0.1","10.0.0.1"]`),
			badRequest, invalid("dns_nameservers", "Duplicate nameserver '10.0.0.1'")},
		{http.MethodPost, subnetsPath, subnet(`"host_routes":[{"destination":"10.0.0.1/8","nexthop":"10.0.0.1"}]`),
			badRequest, invalid("host_routes", "'10.0.0.1/8' is not a valid CIDR")},
		{http.MethodPost, portsPath, `{"port":{"binding:vif_type":"ovs"}}`,
			badRequest, "Failed to parse request. Required attribute 'network_id' not specified"},
		{http.MethodPost, portsPath, `{"port":{"network_id":"x","mac_address":"y"}}`,
			badRequest, invalid("network_id", "'x' is not a valid UUID")},
		{http.MethodPost, portsPath, `{"ports":[{"network_id":"` + networkID + `"},{"colour":1}]}`,
			badRequest, "Unrecognized attribute(s) 'colour'"},
		{http.MethodPost, pools, `{"subnetpool":{"revision_number":1,"name":"a","prefixes":[]}}`,
			badRequest, "Attribute 'revision_number' not allowed in POST"},
	} {
		status, body := networkPolicySend(t, instance, test.method, test.path, test.body, token)

		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", test.body, body)
		assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(body), test.body)
	}

	status, body := networkPolicySend(t, instance, http.MethodPost, subnetsPath,
		`{"subnet":{"network_id":"`+networkID+`","ip_version":"4","cidr":"10.71.0.0/24","dns_nameservers":null}}`, token)
	require.Equal(t, http.StatusCreated, status, "%s", body)
}
