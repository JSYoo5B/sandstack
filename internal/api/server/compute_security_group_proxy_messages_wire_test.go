package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/network/security_group_api.py#L219-L388
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/securitygroup.py#L63-L86
func TestNovaSecurityGroupProxyRepeatsNeutronMessagesWire(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	status, _, body := computeCall(t, instance, member, http.MethodPost, "/os-security-groups",
		`{"security_group":{"name":"web","description":""}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	var created struct {
		Group struct {
			ID string `json:"id"`
		} `json:"security_group"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	const base = networkPath + "/v2.0/"
	network := createPolicyNetworkResource(t, instance, base+"networks", `{"network":{"name":"bound"}}`, member)
	createPolicyNetworkResource(t, instance, base+"subnets",
		`{"subnet":{"network_id":"`+network+`","ip_version":4,"cidr":"10.41.0.0/24"}}`, member)
	createPolicyNetworkResource(t, instance, base+"ports",
		`{"port":{"network_id":"`+network+`","security_groups":["`+created.Group.ID+`"]}}`, member)

	defaultStatus, _, defaultBody := computeCall(t, instance, member, http.MethodPost, "/os-security-groups",
		`{"security_group":{"name":"default","description":""}}`)
	icmpStatus, _, icmpBody := computeCall(t, instance, member, http.MethodPost, "/os-security-group-rules",
		`{"security_group_rule":{"parent_group_id":"`+created.Group.ID+
			`","ip_protocol":"icmp","from_port":-1,"to_port":5}}`)
	usedStatus, _, usedBody := computeCall(t, instance, member, http.MethodDelete,
		"/os-security-groups/"+created.Group.ID, "")

	assert.Equal(t, http.StatusForbidden, defaultStatus)
	assert.JSONEq(t, `{"forbidden":{"code":403,"message":"Default security group already exists."}}`,
		string(defaultBody))
	assert.Equal(t, http.StatusBadRequest, usedStatus)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Security Group `+created.Group.ID+` in use."}}`,
		string(usedBody))
	assert.Equal(t, http.StatusBadRequest, icmpStatus)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"ICMP code (port-range-max) 5 is provided `+
		`but ICMP type (port-range-min) is missing."}}`, string(icmpBody))
}
