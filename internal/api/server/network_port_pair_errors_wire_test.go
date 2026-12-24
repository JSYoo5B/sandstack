package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/allowedaddresspairs.py
func TestNeutronAddressPairAndSecurityGroupErrorsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, _, body := request(t, instance, http.MethodPost, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, resources.networkID), auth)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	portPath := portsPath + "/" + decodeID(t, body, "port")

	const unreadable = "Request Failed: internal server error while processing your request."
	tests := []struct {
		name, attribute, kind, message string
		status                         int
	}{
		{
			name: "address", attribute: `"allowed_address_pairs":[{"ip_address":"x"}]`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest", message: "'x' is not a valid IP address",
		},
		{
			name: "subnet", attribute: `"allowed_address_pairs":[{"ip_address":"x/24"}]`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest", message: "'x/24' is not a valid IP subnet",
		},
		{
			name: "address type", attribute: `"allowed_address_pairs":[{"ip_address":5}]`,
			status: http.StatusInternalServerError, kind: "HTTPInternalServerError", message: unreadable,
		},
		{
			name: "entry", attribute: `"allowed_address_pairs":["x"]`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest",
			message: "Invalid input for allowed_address_pairs. Reason: 'x' is not a dictionary.",
		},
		{
			name: "MAC", attribute: `"allowed_address_pairs":[{"ip_address":"10.0.0.9","mac_address":"zz"}]`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest", message: "'zz' is not a valid MAC address",
		},
		{
			name: "missing address", attribute: `"allowed_address_pairs":[{}]`,
			status: http.StatusBadRequest, kind: "AllowedAddressPairsMissingIP",
			message: "AllowedAddressPair must contain ip_address",
		},
		{
			name: "duplicate",
			attribute: `"allowed_address_pairs":[{"ip_address":"10.0.0.9"},` +
				`{"ip_address":"10.0.0.9","other":1}]`,
			status: http.StatusBadRequest, kind: "DuplicateAddressPairInRequest",
			message: "Request contains duplicate address pair: mac_address None ip_address 10.0.0.9.",
		},
		{
			name: "list", attribute: `"allowed_address_pairs":"x"`,
			status: http.StatusBadRequest, kind: "HTTPBadRequest", message: "Allowed address pairs must be a list.",
		},
		{
			name: "security groups", attribute: `"security_groups":["99999999-9999-4999-8999-999999999999","11111111-1111-4111-8111-111111111111"]`,
			status: http.StatusNotFound, kind: "SecurityGroupNotFound",
			message: "Security group 99999999-9999-4999-8999-999999999999, " +
				"11111111-1111-4111-8111-111111111111 does not exist",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			createStatus, _, created := request(t, instance, http.MethodPost, portsPath,
				fmt.Sprintf(`{"port":{"network_id":%q,%s}}`, resources.networkID, test.attribute), auth)
			updateStatus, _, updated := request(t, instance, http.MethodPut, portPath,
				`{"port":{`+test.attribute+`}}`, auth)

			assert.Equal(t, test.status, createStatus)
			assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(created))
			assert.Equal(t, test.status, updateStatus)
			assert.JSONEq(t, neutronErrorBody(test.kind, test.message), string(updated))
		})
	}
}
