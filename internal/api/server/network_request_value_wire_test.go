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
