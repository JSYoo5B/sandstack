package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/converters.py
func TestNeutronQuotedNumberIsNotAnIntegerWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	for _, value := range []string{"1.5", "1e3", "1500.0"} {
		status, body := networkPolicySend(t, instance, http.MethodPost, networksPath,
			`{"network":{"mtu":"`+value+`"}}`, token)

		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.JSONEq(t, `{"NeutronError":{"type":"InvalidInput","message":"Invalid input for operation: '`+value+
			`' is not an integer.","detail":""}}`, string(body))
	}
}

// https://github.com/openstack/oslo.utils/blob/c235a42180fd192aeec6059cb3ed6c49b326f908/oslo_utils/uuidutils.py
func TestNeutronUUIDFormsReachLookupWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	const id = "11111111222233334444555555555555"

	for _, form := range []string{id, "urn:uuid:" + id, "{" + id + "}"} {
		for _, test := range []struct{ path, body string }{
			{portsPath, `{"port":{"network_id":"` + form + `"}}`},
			{networkPolicySubnetsPath, `{"subnet":{"network_id":"` + form + `","ip_version":4,"cidr":"10.0.0.0/24"}}`},
			{floatingIPsPath, `{"floatingip":{"floating_network_id":"` + form + `"}}`},
		} {
			status, body := networkPolicySend(t, instance, http.MethodPost, test.path, test.body, token)

			assert.Equal(t, http.StatusNotFound, status, "%s", body)
			assert.Contains(t, string(body), `"type":"NetworkNotFound"`)
		}
	}
}
