package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/neutron-lib/blob/d0a1dda6/neutron_lib/api/attributes.py#L164-L237
func TestNeutronRequestAttributeRefusals(t *testing.T) {
	instance := startServer(t, "")
	auth := map[string]string{"X-Auth-Token": authenticate(t, instance).TokenID}

	for _, test := range []struct{ name, path, body, message string }{
		{
			name: "unknown before missing", path: "floatingips",
			body: `{"floatingip":{"zz":1,"aa":1}}`, message: "Unrecognized attribute(s) 'aa, zz'",
		},
		{
			name: "read-only before missing", path: "floatingips",
			body: `{"floatingip":{"id":"x"}}`, message: "Attribute 'id' not allowed in POST",
		},
		{
			name: "missing floating network", path: "floatingips", body: `{"floatingip":{}}`,
			message: "Failed to parse request. Required attribute 'floating_network_id' not specified",
		},
		{
			name: "floating network type", path: "floatingips", body: `{"floatingip":{"floating_network_id":5}}`,
			message: "Invalid input for floating_network_id. Reason: '5' is not a valid UUID.",
		},
		{
			name: "router name type", path: "routers", body: `{"router":{"name":5}}`,
			message: "Invalid input for name. Reason: '5' is not a valid string.",
		},
		{
			name: "router status", path: "routers", body: `{"router":{"status":"ACTIVE"}}`,
			message: "Attribute 'status' not allowed in POST",
		},
		{
			name: "security group name type", path: "security-groups", body: `{"security_group":{"name":null}}`,
			message: "Invalid input for name. Reason: 'None' is not a valid string.",
		},
		{
			name: "security group unknown", path: "security-groups", body: `{"security_group":{"color":"red"}}`,
			message: "Unrecognized attribute(s) 'color'",
		},
		{
			name: "security group nested rules", path: "security-groups",
			body:    `{"security_group":{"security_group_rules":[]}}`,
			message: "Attribute 'security_group_rules' not allowed in POST",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodPost, "/network/v2.0/"+test.path, test.body, auth)

			assert.Equal(t, http.StatusBadRequest, status)
			assert.JSONEq(t, neutronError("HTTPBadRequest", test.message), string(body))
		})
	}
}
