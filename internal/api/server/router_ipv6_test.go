package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/l3_db.py
func TestRouterIPv6InterfacesWire(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	const networks, subnetList = "/network/v2.0/networks", "/network/v2.0/subnets"
	networkID := createPolicyNetworkResource(t, instance, networks, `{"network":{}}`, token)
	createSubnet := func(network, cidr, extra string) string {
		return createPolicyNetworkResource(t, instance, subnetList,
			fmt.Sprintf(`{"subnet":{"network_id":%q,"cidr":%q,"ip_version":6%s}}`, network, cidr, extra), token)
	}
	first := createSubnet(networkID, "fd00:1::/64", "")
	second := createSubnet(networkID, "fd00:2::/64", `,"ipv6_ra_mode":"slaac","ipv6_address_mode":"slaac"`)
	external := createSubnet(networkID, "fd00:3::/64", `,"ipv6_address_mode":"slaac"`)
	routerID := createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, token)
	path := routersPath + "/" + routerID
	change := func(action, body string) (int, []byte) {
		return networkPolicySend(t, instance, http.MethodPut, path+"/"+action, body, token)
	}
	type attachment struct {
		PortID    string   `json:"port_id"`
		SubnetID  string   `json:"subnet_id"`
		SubnetIDs []string `json:"subnet_ids"`
	}
	decode := func(status int, body []byte) attachment {
		require.Equal(t, http.StatusOK, status, "%s", body)
		var result attachment
		require.NoError(t, json.Unmarshal(body, &result))
		return result
	}
	bySubnet := func(id string) string { return fmt.Sprintf(`{"subnet_id":%q}`, id) }

	added := decode(change("add_router_interface", bySubnet(first)))
	appended := decode(change("add_router_interface", bySubnet(second)))
	refusedStatus, refused := change("add_router_interface", bySubnet(external))

	assert.Equal(t, attachment{PortID: added.PortID, SubnetID: second, SubnetIDs: []string{second}}, appended)
	assert.Equal(t, http.StatusBadRequest, refusedStatus)
	assert.JSONEq(t, neutronErrorBody("BadRequest", "Bad router request: IPv6 subnet "+external+
		" configured to receive RAs from an external router cannot be added to Neutron Router."), string(refused))

	routes := `[{"destination":"2001:db8::/64","nexthop":"fd00:2::5"}]`
	status, body := networkPolicySend(t, instance, http.MethodPut, path, `{"router":{"routes":`+routes+`}}`, token)
	assert.Equal(t, http.StatusOK, status, "%s", body)
	assert.Contains(t, string(body), `"routes":`+routes)
	status, body = change("remove_router_interface", bySubnet(second))
	assert.Equal(t, http.StatusConflict, status, "%s", body)
	assertPortNeutronError(t, body, "RouterInterfaceInUseByRoute")
	status, body = change("remove_extraroutes", `{"router":{"routes":`+routes+`}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)

	removed := decode(change("remove_router_interface", bySubnet(second)))
	assert.Equal(t, attachment{PortID: added.PortID, SubnetID: second, SubnetIDs: []string{second}}, removed)
	decode(change("add_router_interface", bySubnet(second)))
	byPort := decode(change("remove_router_interface", fmt.Sprintf(`{"port_id":%q}`, added.PortID)))
	assert.Equal(t, attachment{PortID: added.PortID, SubnetID: first, SubnetIDs: []string{first, second}}, byPort)

	portID := createPolicyNetworkResource(t, instance, "/network/v2.0/ports", fmt.Sprintf(
		`{"port":{"network_id":%q,"fixed_ips":[{"subnet_id":%q},{"subnet_id":%q}]}}`, networkID, first, external), token)
	status, body = change("add_router_interface", fmt.Sprintf(`{"port_id":%q}`, portID))
	assert.Equal(t, http.StatusBadRequest, status, "%s", body)
}

func TestGophercloudAttachesDualStackRouterPort(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	resources := createRouterInterfaceResources(t, provider)
	ctx := t.Context()
	ipv6 := createPolicyNetworkResource(t, instance, "/network/v2.0/subnets", fmt.Sprintf(
		`{"subnet":{"network_id":%q,"cidr":"fd00:9::/64","ip_version":6}}`, resources.networkID), provider.Token())
	port, err := ports.Create(ctx, resources.service, ports.CreateOpts{
		NetworkID: resources.networkID,
		FixedIPs:  []ports.IP{{SubnetID: resources.subnetID}, {SubnetID: ipv6}},
	}).Extract()
	require.NoError(t, err)

	added, err := routers.AddInterface(ctx, resources.service, resources.routerID,
		routers.AddInterfaceOpts{PortID: port.ID}).Extract()

	require.NoError(t, err)
	assert.Equal(t, port.ID, added.PortID)
	assert.Equal(t, port.FixedIPs[len(port.FixedIPs)-1].SubnetID, added.SubnetID)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L295-L350
func TestRouterIPv6ExternalGatewayWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	const subnetList = "/network/v2.0/subnets"
	networkID := createPolicyNetworkResource(t, instance, "/network/v2.0/networks",
		`{"network":{"router:external":true}}`, admin)
	for _, subnet := range []string{
		`"cidr":"198.51.100.0/24","ip_version":4`,
		`"cidr":"2001:db8:1::/64","ip_version":6`,
		`"cidr":"2001:db8:2::/64","ip_version":6,"ipv6_ra_mode":"slaac","ipv6_address_mode":"slaac"`,
	} {
		createPolicyNetworkResource(t, instance, subnetList,
			fmt.Sprintf(`{"subnet":{"network_id":%q,%s}}`, networkID, subnet), admin)
	}

	status, body := networkPolicySend(t, instance, http.MethodPost, routersPath,
		fmt.Sprintf(`{"router":{"external_gateway_info":{"network_id":%q}}}`, networkID), admin)

	require.Equal(t, http.StatusCreated, status, "%s", body)
	var created struct {
		Router struct {
			Gateway routers.GatewayInfo `json:"external_gateway_info"`
		} `json:"router"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	require.Len(t, created.Router.Gateway.ExternalFixedIPs, 3)
}
