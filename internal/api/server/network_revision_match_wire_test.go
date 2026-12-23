package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/services/revisions/revision_plugin.py#L180-L250
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/api/api_common.py#L46-L61
func TestNeutronRevisionMatchGuardsEveryWriteWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	send := func(method, path, body, match string) (int, []byte) {
		headers := map[string]string{"X-Auth-Token": token}
		if match != "" {
			headers["If-Match"] = match
		}
		status, _, data := request(t, instance, method, networkPath+"/v2.0/"+path, body, headers)
		return status, data
	}
	read := func(path string) (map[string]any, int) {
		status, body := send(http.MethodGet, path, "", "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var response map[string]map[string]any
		require.NoError(t, json.Unmarshal(body, &response))
		for _, resource := range response {
			return resource, int(resource["revision_number"].(float64))
		}
		return nil, 0
	}
	create := func(path, body string) string {
		status, data := send(http.MethodPost, path, body, "")
		require.Equal(t, http.StatusCreated, status, "%s", data)
		var response map[string]map[string]any
		require.NoError(t, json.Unmarshal(data, &response))
		for _, resource := range response {
			return resource["id"].(string)
		}
		return ""
	}
	refused := func(method, path, subject, body string) {
		before, revision := read(subject)

		status, data := send(method, path, body, fmt.Sprintf("revision_number=%d", revision+1))

		require.Equal(t, http.StatusPreconditionFailed, status, "%s %s: %s", method, path, data)
		assert.JSONEq(t, neutronError("RevisionNumberConstraintFailed", fmt.Sprintf(
			"Constrained to %d, but current revision is %d", revision+1, revision)), string(data))
		after, _ := read(subject)
		assert.Equal(t, before, after)
	}
	accepted := func(method, path, subject, body string, want int) {
		_, revision := read(subject)

		status, data := send(method, path, body, fmt.Sprintf(`"revision_number=%d"`, revision))

		require.Equal(t, want, status, "%s %s: %s", method, path, data)
	}

	network := create("networks", `{"network":{"name":"guarded"}}`)
	subnet := create("subnets", fmt.Sprintf(
		`{"subnet":{"network_id":%q,"ip_version":4,"cidr":"192.0.2.0/24"}}`, network))
	router := create("routers", `{"router":{"name":"guarded"}}`)
	group := create("security-groups", `{"security_group":{"name":"guarded"}}`)
	rule := create("security-group-rules", fmt.Sprintf(
		`{"security_group_rule":{"security_group_id":%q,"direction":"ingress"}}`, group))
	pool := create("subnetpools", `{"subnetpool":{"name":"guarded","prefixes":["10.0.0.0/16"]}}`)
	addresses := create("address-groups", `{"address_group":{"name":"guarded","addresses":["192.0.2.0/24"]}}`)
	policy := create("qos/policies", `{"policy":{"name":"guarded"}}`)
	parent := create("ports", fmt.Sprintf(`{"port":{"network_id":%q}}`, network))
	child := create("ports", fmt.Sprintf(`{"port":{"network_id":%q}}`, network))
	trunk := create("trunks", fmt.Sprintf(`{"trunk":{"port_id":%q}}`, parent))

	for _, test := range []struct{ path, update string }{
		{"networks/" + network, `{"network":{"name":"changed"}}`},
		{"subnets/" + subnet, `{"subnet":{"name":"changed"}}`},
		{"routers/" + router, `{"router":{"name":"changed"}}`},
		{"security-groups/" + group, `{"security_group":{"description":"changed"}}`},
		{"subnetpools/" + pool, `{"subnetpool":{"name":"changed"}}`},
		{"address-groups/" + addresses, `{"address_group":{"name":"changed"}}`},
		{"qos/policies/" + policy, `{"policy":{"name":"changed"}}`},
		{"trunks/" + trunk, `{"trunk":{"name":"changed"}}`},
		{"ports/" + child, `{"port":{"name":"changed"}}`},
	} {
		refused(http.MethodPut, test.path, test.path, test.update)
		accepted(http.MethodPut, test.path, test.path, test.update, http.StatusOK)
	}
	for _, test := range []struct{ subject, action, body string }{
		{"routers/" + router, "add_router_interface", fmt.Sprintf(`{"subnet_id":%q}`, subnet)},
		{"routers/" + router, "add_extraroutes", `{"router":{"routes":[{"destination":"198.51.100.0/24","nexthop":"192.0.2.10"}]}}`},
		{"routers/" + router, "remove_extraroutes", `{"router":{"routes":[{"destination":"198.51.100.0/24","nexthop":"192.0.2.10"}]}}`},
		{"routers/" + router, "remove_router_interface", fmt.Sprintf(`{"subnet_id":%q}`, subnet)},
		{"subnetpools/" + pool, "add_prefixes", `{"prefixes":["10.1.0.0/16"]}`},
		{"address-groups/" + addresses, "add_addresses", `{"addresses":["198.51.100.0/24"]}`},
		{"address-groups/" + addresses, "remove_addresses", `{"addresses":["198.51.100.0/24"]}`},
		{"trunks/" + trunk, "add_subports",
			fmt.Sprintf(`{"sub_ports":[{"port_id":%q,"segmentation_type":"vlan","segmentation_id":7}]}`, child)},
		{"trunks/" + trunk, "remove_subports", fmt.Sprintf(`{"sub_ports":[{"port_id":%q}]}`, child)},
	} {
		path := test.subject + "/" + test.action

		refused(http.MethodPut, path, test.subject, test.body)
		accepted(http.MethodPut, path, test.subject, test.body, http.StatusOK)
	}
	for _, action := range []string{"add_addresses", "remove_addresses"} {
		status, data := send(http.MethodPut, "address-groups/"+addresses+"/"+action, `{"addresses":[]}`,
			"revision_number=999")

		require.Equal(t, http.StatusOK, status, "%s: %s", action, data)
	}
	for _, path := range []string{
		"trunks/" + trunk, "ports/" + child, "ports/" + parent, "routers/" + router,
		"security-group-rules/" + rule, "security-groups/" + group, "address-groups/" + addresses,
		"qos/policies/" + policy, "subnetpools/" + pool, "subnets/" + subnet, "networks/" + network,
	} {
		refused(http.MethodDelete, path, path, "")
		accepted(http.MethodDelete, path, path, "", http.StatusNoContent)
	}

	external := create("floatingips", fmt.Sprintf(
		`{"floatingip":{"floating_network_id":%q}}`, externalNetworkID))
	refused(http.MethodPut, "floatingips/"+external, "floatingips/"+external, `{"floatingip":{"description":"changed"}}`)
	refused(http.MethodDelete, "floatingips/"+external, "floatingips/"+external, "")
	accepted(http.MethodDelete, "floatingips/"+external, "floatingips/"+external, "", http.StatusNoContent)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/db_base_plugin_v2.py
func TestNeutronRevisionMatchFollowsOtherRefusalsWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token(), "If-Match": "revision_number=99"}
	network := createPolicyNetworkResource(t, instance, networksPath,
		`{"network":{"name":"busy"}}`, provider.Token())
	createPolicyNetworkResource(t, instance, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, network), provider.Token())

	inUse, _, inUseBody := request(t, instance, http.MethodDelete, networksPath+"/"+network, "", auth)
	missing, _, missingBody := request(t, instance, http.MethodDelete, networksPath+"/"+missingNetworkMarker, "", auth)

	assert.Equal(t, http.StatusConflict, inUse, "%s", inUseBody)
	assert.Equal(t, http.StatusNotFound, missing, "%s", missingBody)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	listed, err := networks.Get(t.Context(), client, network).Extract()
	require.NoError(t, err)
	assert.Equal(t, "busy", listed.Name)
}
