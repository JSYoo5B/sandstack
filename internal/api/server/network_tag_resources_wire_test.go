package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/extensions/tagging.py
func TestEveryTaggableResourceRevisesAndFiltersByTagWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	const base = "/network/v2.0/"
	create := func(collection, body string) string {
		return createPolicyNetworkResource(t, instance, base+collection, body, admin)
	}
	network := create("networks", `{"network":{}}`)
	subnet := create("subnets", `{"subnet":{"network_id":"`+network+`","ip_version":4,"cidr":"10.1.0.0/24"}}`)
	port := create("ports", `{"port":{"network_id":"`+network+`"}}`)
	external := create("networks", `{"network":{"router:external":true}}`)
	create("subnets", `{"subnet":{"network_id":"`+external+`","ip_version":4,"cidr":"198.51.100.0/24"}}`)
	resources := map[string]string{
		"networks":        network,
		"subnets":         subnet,
		"ports":           port,
		"routers":         create("routers", `{"router":{}}`),
		"security-groups": create("security-groups", `{"security_group":{"name":"tagged"}}`),
		"floatingips":     create("floatingips", `{"floatingip":{"floating_network_id":"`+external+`"}}`),
		"subnetpools":     create("subnetpools", `{"subnetpool":{"name":"p","prefixes":["10.40.0.0/16"]}}`),
		"trunks": create("trunks", `{"trunk":{"port_id":"`+
			create("ports", `{"port":{"network_id":"`+network+`"}}`)+`"}}`),
		"qos/policies": create("qos/policies", `{"policy":{}}`),
	}

	for collection, id := range resources {
		member := base + collection + "/" + id
		revision := func() int {
			status, body := networkPolicySend(t, instance, http.MethodGet, member, "", admin)
			require.Equal(t, http.StatusOK, status, "%s", body)
			var shown map[string]struct {
				Revision int `json:"revision_number"`
			}
			require.NoError(t, json.Unmarshal(body, &shown))
			for _, resource := range shown {
				return resource.Revision
			}
			return 0
		}
		before := revision()

		status, body := networkPolicySend(t, instance, http.MethodPost, member+"/tags",
			`{"tags":["red","blue"]}`, admin)

		assert.Equal(t, http.StatusOK, status, "%s: %s", collection, body)
		assert.Equal(t, before+1, revision(), collection)
		for query, matches := range map[string]bool{
			"tags=red,blue": true, "tags=red,green": false,
			"tags-any=red,green": true, "tags-any=green": false,
			"not-tags=red,green": true, "not-tags=red,blue": false,
			"not-tags-any=green": true, "not-tags-any=red,green": false,
		} {
			status, body := networkPolicySend(t, instance, http.MethodGet,
				base+collection+"?id="+id+"&"+query, "", admin)

			require.Equal(t, http.StatusOK, status, "%s %s: %s", collection, query, body)
			var listed map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &listed))
			found := false
			for _, value := range listed {
				var items []struct {
					ID string `json:"id"`
				}
				if json.Unmarshal(value, &items) == nil {
					for _, item := range items {
						found = found || item.ID == id
					}
				}
			}
			assert.Equal(t, matches, found, "%s %s", collection, query)
		}
	}
}
