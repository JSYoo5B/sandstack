package network

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// PolicyHook marks submitted fields in attributes_to_update. _build_match_rule
// then adds their rules in resource-schema order, regardless of JSON order.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/pecan_wsgi/hooks/policy_enforcement.py#L100-L129
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/policy.py#L199-L255
func TestPortMACUpdatePolicyRule(t *testing.T) {
	const base = "(rule:update_port and rule:update_port:mac_address)"
	tests := []struct {
		name string
		body string
		rule string
	}{
		{"MAC only", `{"mac_address":"02:00:00:00:00:01"}`, base},
		{"regeneration is explicit", `{"mac_address":null}`, base},
		{"explicit false security", `{"port_security_enabled":false,"mac_address":"m"}`,
			"(" + base + " and rule:update_port:port_security_enabled)"},
		{"empty fixed IPs", `{"mac_address":"m","fixed_ips":[]}`,
			"(" + base + " and rule:update_port:fixed_ips)"},
		{"one nested key", `{"mac_address":"m","fixed_ips":[{"ip_address":"i"}]}`,
			"(" + base + " and (rule:update_port:fixed_ips and (rule:update_port:fixed_ips:ip_address)))"},
		{"subnet before IP", `{"mac_address":"m","fixed_ips":[{"subnet_id":"s","ip_address":"i"}]}`,
			"(" + base + " and (rule:update_port:fixed_ips and " +
				"(rule:update_port:fixed_ips:subnet_id and rule:update_port:fixed_ips:ip_address)))"},
		{"IP before subnet", `{"mac_address":"m","fixed_ips":[{"ip_address":"i","subnet_id":"s"}]}`,
			"(" + base + " and (rule:update_port:fixed_ips and " +
				"(rule:update_port:fixed_ips:ip_address and rule:update_port:fixed_ips:subnet_id)))"},
		{"null pairs still add a clause", `{"mac_address":"m","allowed_address_pairs":null}`,
			"(" + base + " and rule:update_port:allowed_address_pairs)"},
		{"empty pairs and explicit true security", `{"port_security_enabled":true,"allowed_address_pairs":[],"mac_address":"m"}`,
			"((" + base + " and rule:update_port:allowed_address_pairs) and rule:update_port:port_security_enabled)"},
		{"pair entry order and repeated clauses", `{"allowed_address_pairs":[{"ip_address":"i","mac_address":"m"},{"mac_address":"n","ip_address":"j"}],"mac_address":"m"}`,
			"(" + base + " and (rule:update_port:allowed_address_pairs and " +
				"(rule:update_port:allowed_address_pairs:ip_address and rule:update_port:allowed_address_pairs:mac_address and " +
				"rule:update_port:allowed_address_pairs:mac_address and rule:update_port:allowed_address_pairs:ip_address)))"},
		{"duplicate key keeps its first dictionary position", `{"mac_address":"m","allowed_address_pairs":[{"ip_address":"i","mac_address":"m","ip_address":"j"}]}`,
			"(" + base + " and (rule:update_port:allowed_address_pairs and " +
				"(rule:update_port:allowed_address_pairs:ip_address and rule:update_port:allowed_address_pairs:mac_address)))"},
		{"combined fields follow schema order", `{"port_security_enabled":false,"allowed_address_pairs":[{"mac_address":"m","ip_address":"i"}],"fixed_ips":[{"ip_address":"i","subnet_id":"s"}],"mac_address":"m"}`,
			"(((" + base + " and (rule:update_port:fixed_ips and " +
				"(rule:update_port:fixed_ips:ip_address and rule:update_port:fixed_ips:subnet_id))) and " +
				"(rule:update_port:allowed_address_pairs and (rule:update_port:allowed_address_pairs:mac_address and " +
				"rule:update_port:allowed_address_pairs:ip_address))) and rule:update_port:port_security_enabled)"},
		{"other fields add no clauses", `{"mac_address":"m","security_groups":[],"name":"p","description":"d","admin_state_up":false,"extra_dhcp_opts":[]}`, base},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(test.body), &fields))

			actual := portMACUpdatePolicyRule(fields)

			assert.Equal(t, test.rule+" is disallowed by policy", actual)
		})
	}
}
