package network

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Expectations follow Neutron's _build_match_rule and oslo.policy AndCheck.
// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/policy.py#L199-L255
func TestPortMACCreatePolicyRule(t *testing.T) {
	const base = "(rule:create_port and rule:create_port:mac_address)"
	tests := []struct {
		name string
		body string
		rule string
	}{
		{"bare MAC", `{"network_id":"network","mac_address":"fa:16:3e:00:00:01"}`, base},
		{"null MAC is explicit", `{"mac_address":null}`, base},
		{"empty fixed IPs", `{"mac_address":"a","fixed_ips":[]}`,
			"(" + base + " and rule:create_port:fixed_ips)"},
		{"subnet only", `{"mac_address":"a","fixed_ips":[{"subnet_id":"s"}]}`,
			"(" + base + " and (rule:create_port:fixed_ips and (rule:create_port:fixed_ips:subnet_id)))"},
		{"subnet then IP", `{"mac_address":"a","fixed_ips":[{"subnet_id":"s","ip_address":"i"}]}`,
			"(" + base + " and (rule:create_port:fixed_ips and " +
				"(rule:create_port:fixed_ips:subnet_id and rule:create_port:fixed_ips:ip_address)))"},
		{"IP then subnet", `{"mac_address":"a","fixed_ips":[{"ip_address":"i","subnet_id":"s"}]}`,
			"(" + base + " and (rule:create_port:fixed_ips and " +
				"(rule:create_port:fixed_ips:ip_address and rule:create_port:fixed_ips:subnet_id)))"},
		{"empty pairs and explicit security", `{"port_security_enabled":true,"security_groups":[],"allowed_address_pairs":[],"mac_address":"a"}`,
			"((" + base + " and rule:create_port:allowed_address_pairs) and rule:create_port:port_security_enabled)"},
		{"null pairs", `{"mac_address":"a","allowed_address_pairs":null}`,
			"(" + base + " and rule:create_port:allowed_address_pairs)"},
		{"one pair key", `{"mac_address":"a","allowed_address_pairs":[{"ip_address":"i"}]}`,
			"(" + base + " and (rule:create_port:allowed_address_pairs and " +
				"(rule:create_port:allowed_address_pairs:ip_address)))"},
		{"pair order and repeated keys", `{"mac_address":"a","allowed_address_pairs":[{"ip_address":"i","mac_address":"m"},{"mac_address":"n","ip_address":"j"}]}`,
			"(" + base + " and (rule:create_port:allowed_address_pairs and " +
				"(rule:create_port:allowed_address_pairs:ip_address and rule:create_port:allowed_address_pairs:mac_address and " +
				"rule:create_port:allowed_address_pairs:mac_address and rule:create_port:allowed_address_pairs:ip_address)))"},
		{"combined fields", `{"port_security_enabled":false,"allowed_address_pairs":[{"ip_address":"i","mac_address":"m"}],"fixed_ips":[{"subnet_id":"s","ip_address":"i"}],"mac_address":"a"}`,
			"(((" + base + " and (rule:create_port:fixed_ips and " +
				"(rule:create_port:fixed_ips:subnet_id and rule:create_port:fixed_ips:ip_address))) and " +
				"(rule:create_port:allowed_address_pairs and (rule:create_port:allowed_address_pairs:ip_address and " +
				"rule:create_port:allowed_address_pairs:mac_address))) and rule:create_port:port_security_enabled)"},
		{"unenforced fields", `{"mac_address":"a","security_groups":["sg"],"name":"port","admin_state_up":false,"description":"d","tags":["t"],"extra_dhcp_opts":[]}`, base},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(test.body), &fields))

			actual := portMACCreatePolicyRule(fields)

			assert.Equal(t, test.rule+" is disallowed by policy", actual)
		})
	}
}
