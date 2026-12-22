package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/securitygroup.py#L230-L285
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L767-L890
func TestNeutronSecurityGroupRuleCreateDefaultsAndValidationWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	group, err := groups.Create(t.Context(), client, groups.CreateOpts{Name: "defaults"}).Extract()
	require.NoError(t, err)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	create := func(fields string) (int, []byte) {
		body := fmt.Sprintf(`{"security_group_rule":{"security_group_id":%q,"direction":"ingress"%s}}`, group.ID, fields)
		status, _, response := request(t, instance, http.MethodPost, securityGroupRulesPath, body, auth)
		return status, response
	}
	created := func(fields string) map[string]any {
		status, body := create(fields)
		require.Equal(t, http.StatusCreated, status, "%s", body)
		var response struct {
			Rule map[string]any `json:"security_group_rule"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		return response.Rule
	}

	defaulted := created("")
	ported := created(`,"protocol":"sctp","port_range_min":"80","port_range_max":81`)
	numbered := created(`,"protocol":112`)

	assert.Equal(t, "IPv4", defaulted["ethertype"])
	assert.Nil(t, defaulted["protocol"])
	assert.Equal(t, "sctp", ported["protocol"])
	assert.EqualValues(t, 80, ported["port_range_min"])
	assert.Equal(t, "112", numbered["protocol"])

	for _, test := range []struct {
		fields, kind, message string
		status                int
	}{
		{
			`,"protocol":"vrrp"`, "SecurityGroupRuleExists",
			"Security group rule already exists. Rule id is " + numbered["id"].(string) + ".", http.StatusConflict,
		},
		{
			`,"ethertype":null`, "SecurityGroupRuleInvalidEtherType",
			"Security group rule for ethertype 'None' not supported. Allowed values are ['IPv4', 'IPv6'].",
			http.StatusBadRequest,
		},
		{
			`,"protocol":"gre","port_range_min":1`, "SecurityGroupInvalidProtocolForPort",
			"Ports cannot be specified for protocol 47. Ports are only supported for DCCP, SCTP, TCP, UDP, UDPLITE.",
			http.StatusBadRequest,
		},
		{
			`,"protocol":"tcp","port_range_min":2,"port_range_max":1`, "SecurityGroupInvalidPortRange",
			"For TCP/UDP protocols, port_range_min must be <= port_range_max", http.StatusBadRequest,
		},
		{
			`,"protocol":"ipv6-route"`, "SecurityGroupEthertypeConflictWithProtocol",
			"Invalid ethertype IPv4 for protocol ipv6-route.", http.StatusBadRequest,
		},
		{
			`,"remote_ip_prefix":"2001:db8::1"`, "SecurityGroupRuleParameterConflict",
			"Conflicting value ethertype IPv4 for CIDR 2001:db8::1/128", http.StatusBadRequest,
		},
		{`,"unknown":1`, "HTTPBadRequest", "Unrecognized attribute(s) 'unknown'", http.StatusBadRequest},
		{`,"id":"x"`, "HTTPBadRequest", "Attribute 'id' not allowed in POST", http.StatusBadRequest},
	} {
		status, body := create(test.fields)

		assert.Equal(t, test.status, status, "%s", body)
		assert.JSONEq(t, neutronError(test.kind, test.message), string(body))
	}
	for _, test := range []struct{ body, message string }{
		{`{"direction":"ingress"}`, "Failed to parse request. Required attribute 'security_group_id' not specified"},
		{`{"security_group_id":"x"}`, "Failed to parse request. Required attribute 'direction' not specified"},
		{
			`{"security_group_id":"x","direction":"both"}`,
			"Invalid input for direction. Reason: both is not in valid_values.",
		},
	} {
		status, _, body := request(t, instance, http.MethodPost, securityGroupRulesPath,
			`{"security_group_rule":`+test.body+`}`, auth)

		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		assert.JSONEq(t, neutronError("HTTPBadRequest", test.message), string(body))
	}
}
