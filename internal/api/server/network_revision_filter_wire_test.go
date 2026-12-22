package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/revisions.py
func TestNeutronListsFilterByRevisionNumberWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	create := func(collection, body string) string {
		return createPolicyNetworkResource(t, instance, networkPath+"/v2.0/"+collection, body, token)
	}
	list := func(collection, key, query string) []string {
		status, body := networkPolicySend(t, instance, http.MethodGet,
			networkPath+"/v2.0/"+collection+"?"+query, "", token)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &response))
		var items []struct{ ID string }
		require.NoError(t, json.Unmarshal(response[key], &items))
		ids := []string{}
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		return ids
	}
	network := create("networks", `{"network":{"name":"revised"}}`)
	subnet := create("subnets", `{"subnet":{"network_id":"`+network+`","ip_version":4,"cidr":"10.20.0.0/24"}}`)
	port := create("ports", `{"port":{"network_id":"`+network+`"}}`)
	router := create("routers", `{"router":{}}`)
	group := create("security-groups", `{"security_group":{"name":"revised"}}`)
	rule := create("security-group-rules",
		`{"security_group_rule":{"security_group_id":"`+group+`","direction":"ingress","ethertype":"IPv4"}}`)
	floatingIP := create("floatingips", `{"floatingip":{"floating_network_id":"`+externalNetworkID+`"}}`)
	pool := create("subnetpools", `{"subnetpool":{"name":"revised","prefixes":["10.64.0.0/16"]}}`)
	addresses := create("address-groups", `{"address_group":{"name":"revised"}}`)
	trunk := create("trunks", `{"trunk":{"port_id":"`+port+`"}}`)
	policy := create("qos/policies", `{"policy":{"name":"revised"}}`)

	for _, test := range []struct{ collection, key, id string }{
		{"networks", "networks", network},
		{"subnets", "subnets", subnet},
		{"ports", "ports", port},
		{"routers", "routers", router},
		{"security-groups", "security_groups", group},
		{"security-group-rules", "security_group_rules", rule},
		{"floatingips", "floatingips", floatingIP},
		{"subnetpools", "subnetpools", pool},
		{"address-groups", "address_groups", addresses},
		{"trunks", "trunks", trunk},
		{"qos/policies", "policies", policy},
	} {
		t.Run(test.collection, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, http.MethodGet,
				networkPath+"/v2.0/"+test.collection+"/"+test.id, "", token)
			require.Equal(t, http.StatusOK, status, "%s", body)
			var shown map[string]struct {
				Revision json.Number `json:"revision_number"`
			}
			require.NoError(t, json.Unmarshal(body, &shown))
			revision := ""
			for _, item := range shown {
				revision = item.Revision.String()
			}
			require.NotEmpty(t, revision)

			matched := list(test.collection, test.key, "id="+test.id+"&revision_number=99&revision_number="+revision)
			unmatched := list(test.collection, test.key, "id="+test.id+"&revision_number=99")
			malformed := list(test.collection, test.key, "id="+test.id+"&revision_number=latest")

			assert.Contains(t, matched, test.id)
			assert.NotContains(t, unmatched, test.id)
			assert.NotContains(t, malformed, test.id)
		})
	}
}
