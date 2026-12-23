package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py#L1499-L1504
func TestOnboardSkipsSubnetsOutsideTheCallersScope(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	networkID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks", `{"network":{}}`, member)
	ownID := createPolicyNetworkResource(t, instance, "/network/v2.0/subnets",
		`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"cidr":"10.20.0.0/24"}}`, member)
	foreignID := createPolicyNetworkResource(t, instance, "/network/v2.0/subnets",
		`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"cidr":"10.30.0.0/24",`+
			`"project_id":"another-project"}}`, admin)
	poolID := createPolicyNetworkResource(t, instance, "/network/v2.0/subnetpools",
		`{"subnetpool":{"name":"pool","prefixes":["192.168.0.0/16"]}}`, member)

	status, onboarded := networkPolicySend(t, instance, http.MethodPut,
		"/network/v2.0/subnetpools/"+poolID+"/onboard_network_subnets", `{"network_id":"`+networkID+`"}`, member)

	require.Equal(t, http.StatusOK, status, "%s", onboarded)
	assert.JSONEq(t, `[{"id":"`+ownID+`","cidr":"10.20.0.0/24"}]`, string(onboarded))
	_, shown := networkPolicySend(t, instance, http.MethodGet, "/network/v2.0/subnets/"+foreignID, "", admin)
	assert.NotContains(t, string(shown), poolID)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/securitygroups_db.py#L413-L434
func TestBulkSecurityGroupRulesBelongToTheRequestingProject(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	groupID := createPolicyNetworkResource(t, instance, "/network/v2.0/security-groups",
		`{"security_group":{"name":"shared-rules","project_id":"another-project"}}`, admin)

	status, data := networkPolicySend(t, instance, http.MethodPost, "/network/v2.0/security-group-rules",
		`{"security_group_rules":[{"security_group_id":"`+groupID+`","direction":"ingress",`+
			`"protocol":"tcp","port_range_min":22,"port_range_max":22}]}`, admin)
	_, single := networkPolicySend(t, instance, http.MethodPost, "/network/v2.0/security-group-rules",
		`{"security_group_rule":{"security_group_id":"`+groupID+`","direction":"ingress",`+
			`"protocol":"tcp","port_range_min":80,"port_range_max":80}}`, admin)

	require.Equal(t, http.StatusCreated, status, "%s", data)
	require.NotEmpty(t, member)
	var bulk struct {
		Rules []struct {
			ProjectID string `json:"project_id"`
		} `json:"security_group_rules"`
	}
	var one struct {
		Rule struct {
			ProjectID string `json:"project_id"`
		} `json:"security_group_rule"`
	}
	require.NoError(t, json.Unmarshal(data, &bulk))
	require.NoError(t, json.Unmarshal(single, &one))
	require.Len(t, bulk.Rules, 1)
	assert.Equal(t, one.Rule.ProjectID, bulk.Rules[0].ProjectID)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py#L1291-L1360
func TestFloatingIPUsesAnExtraExternalGateway(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	secondID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks",
		`{"network":{"router:external":true}}`, admin)
	createPolicyNetworkResource(t, instance, "/network/v2.0/subnets",
		`{"subnet":{"network_id":"`+secondID+`","ip_version":4,"cidr":"198.51.100.0/24"}}`, admin)
	networkID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks", `{"network":{}}`, member)
	subnetID := createPolicyNetworkResource(t, instance, "/network/v2.0/subnets",
		`{"subnet":{"network_id":"`+networkID+`","ip_version":4,"cidr":"10.40.0.0/24"}}`, member)
	portID := createPolicyNetworkResource(t, instance, "/network/v2.0/ports",
		`{"port":{"network_id":"`+networkID+`"}}`, member)
	routerID := createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, member)
	send := func(method, path, body string) (int, []byte) {
		return networkPolicySend(t, instance, method, path, body, member)
	}
	status, data := send(http.MethodPut, routersPath+"/"+routerID+"/add_router_interface",
		`{"subnet_id":"`+subnetID+`"}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	status, data = send(http.MethodPut, routersPath+"/"+routerID+"/add_external_gateways",
		`{"router":{"external_gateways":[{"network_id":"`+externalNetworkID+`"},`+
			`{"network_id":"`+secondID+`"}]}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)

	automatic, created := send(http.MethodPost, "/network/v2.0/floatingips",
		`{"floatingip":{"floating_network_id":"`+secondID+`","port_id":"`+portID+`"}}`)

	require.Equal(t, http.StatusCreated, automatic, "%s", created)
	assert.Contains(t, string(created), routerID)
}
