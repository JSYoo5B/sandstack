package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/network.py#L217-L264
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/subnet.py#L152-L163
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/port.py#L398-L445
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/router.py#L211-L222
func TestNetworkResponsesHideAdminAttributesFromMembersWire(t *testing.T) {
	instance := startServer(t, "")
	member := authenticate(t, instance).Token()
	admin := issueAdminToken(t, instance, "").ID
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, member)
	subnet := createPolicyNetworkResource(t, instance, networkPolicySubnetsPath, fmt.Sprintf(
		`{"subnet":{"network_id":%q,"cidr":"10.1.0.0/24","ip_version":4}}`, network), member)
	port := createPolicyNetworkResource(t, instance, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, network), member)
	router := createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, member)

	for _, test := range []struct {
		resource, path, id string
		hidden             []string
	}{
		{"network", networksPath, network,
			[]string{"provider:network_type", "provider:physical_network", "provider:segmentation_id"}},
		{"subnet", networkPolicySubnetsPath, subnet, []string{"segment_id"}},
		{"port", portsPath, port,
			[]string{"binding:host_id", "binding:profile", "binding:vif_type", "binding:vif_details"}},
		{"router", routersPath, router, []string{"ha"}},
	} {
		t.Run(test.resource, func(t *testing.T) {
			show := func(token string) map[string]any {
				status, body := networkPolicySend(t, instance, http.MethodGet, test.path+"/"+test.id, "", token)
				require.Equal(t, http.StatusOK, status, "%s", body)
				var shown map[string]map[string]any
				require.NoError(t, json.Unmarshal(body, &shown))
				return shown[test.resource]
			}
			list := func(token string) map[string]any {
				status, body := networkPolicySend(t, instance, http.MethodGet, test.path+"?id="+test.id, "", token)
				require.Equal(t, http.StatusOK, status, "%s", body)
				var listed map[string][]map[string]any
				require.NoError(t, json.Unmarshal(body, &listed))
				require.Len(t, listed[test.resource+"s"], 1)
				return listed[test.resource+"s"][0]
			}

			memberViews := []map[string]any{show(member), list(member)}
			adminViews := []map[string]any{show(admin), list(admin)}

			for i := range memberViews {
				for _, attribute := range test.hidden {
					assert.NotContains(t, memberViews[i], attribute)
					assert.Contains(t, adminViews[i], attribute)
				}
			}
		})
	}
}
