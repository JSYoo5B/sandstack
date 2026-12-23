package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L77-L118
func TestNetworkListsRefuseUnknownFiltersWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID

	for _, collection := range []string{
		"address-groups", "address-scopes", "agents", "availability_zones", "default-security-group-rules",
		"floatingip_pools", "floatingips", "network-ip-availabilities", "networks", "ports", "qos/policies",
		"qos/rule-types", "rbac-policies", "routers", "security-group-rules", "security-groups", "segments",
		"subnetpools", "subnets", "trunks",
	} {
		status, body := networkPolicySend(t, instance, http.MethodGet,
			networkPath+"/v2.0/"+collection+"?bogus=1", "", token)

		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", collection, body)
		assert.Contains(t, string(body), "['bogus'] is invalid attribute for filtering", collection)
	}
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/external_net_db.py#L53-L62
func TestSubnetExternalAndPortAllocationFiltersWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	count := func(path, collection string) int {
		status, body := networkPolicySend(t, instance, http.MethodGet, networkPath+"/v2.0/"+path, "", token)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var listed map[string][]any
		require.NoError(t, json.Unmarshal(body, &listed))
		return len(listed[collection])
	}

	assert.Equal(t, count("subnets", "subnets"),
		count("subnets?router:external=true", "subnets")+count("subnets?router:external=false", "subnets"))
	assert.Positive(t, count("subnets?router:external=true", "subnets"))
	assert.Equal(t, count("ports", "ports"), count("ports?ip_allocation=immediate", "ports"))
	assert.Zero(t, count("ports?ip_allocation=deferred", "ports"))
	count("security-group-rules?normalized_cidr=10.0.0.0/24", "security_group_rules")
}
