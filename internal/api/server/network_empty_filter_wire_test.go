package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py
func TestNeutronEmptyStringFiltersWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	create := func(collection, body string) string {
		return createPolicyNetworkResource(t, instance, networkPath+"/v2.0/"+collection, body, token)
	}
	network := create("networks", `{"network":{"name":""}}`)
	create("subnets", `{"subnet":{"network_id":"`+network+`","ip_version":4,"cidr":"10.30.0.0/24"}}`)
	create("subnetpools", `{"subnetpool":{"name":"unscoped","prefixes":["10.64.0.0/16"]}}`)

	for _, test := range []struct {
		path, key string
		count     int
	}{
		{"networks?name=&id=" + network, "networks", 1},
		{"networks?revision_number=", "networks", 0},
		{"subnets?name=&network_id=" + network, "subnets", 1},
		{"subnets?subnetpool_id=", "subnets", 0},
		{"subnets?segment_id=", "subnets", 0},
		{"subnets?ipv6_ra_mode=", "subnets", 0},
		{"subnets?ipv6_address_mode=", "subnets", 0},
		{"subnetpools?address_scope_id=", "subnetpools", 0},
	} {
		t.Run(test.path, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, http.MethodGet, networkPath+"/v2.0/"+test.path, "", token)

			require.Equal(t, http.StatusOK, status, "%s", body)
			var listed map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &listed))
			var items []struct{ ID string }
			require.NoError(t, json.Unmarshal(listed[test.key], &items))
			assert.Len(t, items, test.count)
		})
	}

	for _, path := range []string{
		"networks?admin_state_up=", "networks?mtu=", "networks?provider:segmentation_id=",
		"segments?segmentation_id=", "security-group-rules?protocol=", "security-group-rules?port_range_min=",
	} {
		t.Run(path, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, http.MethodGet, networkPath+"/v2.0/"+path, "", token)

			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		})
	}

	status, body := networkPolicySend(t, instance, http.MethodGet,
		networkPath+"/v2.0/extensions/empty-string-filtering", "", token)
	assert.Equal(t, http.StatusOK, status, "%s", body)
}
