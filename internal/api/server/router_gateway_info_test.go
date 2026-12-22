package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRouterGatewayInfoValidationWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	const routersPath = "/network/v2.0/routers"
	send := func(method, path, body string) (int, []byte) {
		return networkPolicySend(t, instance, method, path, body, token)
	}
	gatewayInfo := func(value string) string {
		return `{"router":{"external_gateway_info":` + value + `}}`
	}
	const reason = "Invalid input for external_gateway_info. Reason: "

	for _, tc := range []struct {
		name    string
		value   string
		message string
	}{
		{name: "not a dictionary", value: `"public"`, message: "'public' is not a dictionary"},
		{
			name: "network ID missing", value: `{"enable_snat":false}`,
			message: "Validation of dictionary's keys failed. Expected keys: {'network_id'} Provided keys: {'enable_snat'}",
		},
		{
			name: "unexpected key", value: fmt.Sprintf(`{"network_id":%q,"qos":1}`, externalNetworkID),
			message: "Unexpected keys supplied: qos",
		},
		{name: "network ID not a UUID", value: `{"network_id":"public"}`, message: "'public' is not a valid UUID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := send(http.MethodPost, routersPath, gatewayInfo(tc.value))

			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(
				`{"NeutronError":{"type":"HTTPBadRequest","message":%q,"detail":""}}`, reason+tc.message+".",
			), string(body))
		})
	}

	for _, value := range []string{`null`, `{}`, `""`, `[]`, `false`, `0`} {
		t.Run("no gateway from "+value, func(t *testing.T) {
			status, body := send(http.MethodPost, routersPath, gatewayInfo(value))

			assert.Equal(t, http.StatusCreated, status, "%s", body)
			assert.Contains(t, string(body), `"external_gateway_info":null`)
		})
	}
}
