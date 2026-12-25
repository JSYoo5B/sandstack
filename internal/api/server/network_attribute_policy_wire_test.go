package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Neutron checks the policy of an attribute that its definition enforces and
// that the request sets. A create ignores a value equal to the default. An
// attribute without a rule of its own takes the default rule, which only the
// owner's project and admin pass.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/policy.py#L122-L252
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/conf/policies/port.py#L85-L843
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/subnet_service_types.py#L32-L42
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/definitions/segment.py#L114-L127
func TestNetworkAttributePoliciesByRoleWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	project := tokenProjectID(t, owner)
	admin := issueAdminToken(t, instance, "").ID
	tokens := map[string]string{
		"admin":   admin,
		"manager": imagePolicyToken(t, instance, project, "manager"),
		"member":  owner.Token(),
		"reader":  imagePolicyToken(t, instance, project, "reader"),
		"service": imagePolicyToken(t, instance, createPolicyProject(t, instance, admin, "services"), "service"),
	}
	create := func(path, body, token string) string {
		return createPolicyNetworkResource(t, instance, path, body, token)
	}
	own := create(networksPath, `{"network":{}}`, owner.Token())
	ownSubnet := create(networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+own+`","cidr":"10.1.0.0/16","ip_version":4}}`, owner.Token())
	port := create(portsPath, `{"port":{"network_id":"`+own+`"}}`, owner.Token())
	routed := create(networksPath, `{"network":{}}`, owner.Token())
	shared := create(networksPath, `{"network":{"shared":true}}`, admin)
	sharedSubnet := create(networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+shared+`","cidr":"10.2.0.0/16","ip_version":4}}`, admin)
	external := create(networksPath, `{"network":{"router:external":true}}`, admin)
	create(networkPolicySubnetsPath,
		`{"subnet":{"network_id":"`+external+`","cidr":"192.0.2.0/24","ip_version":4}}`, admin)
	router := create(routersPath, `{"router":{"external_gateway_info":{"network_id":"`+external+`"}}}`, owner.Token())
	group := create(securityGroupsPath, `{"security_group":{"name":"g"}}`, owner.Token())
	qos := create(networkPath+"/v2.0/qos/policies", `{"policy":{"name":"q","shared":true}}`, admin)
	status, listed := networkPolicySend(t, instance, http.MethodGet,
		networkPath+"/v2.0/segments?network_id="+routed, "", admin)
	require.Equal(t, http.StatusOK, status, "%s", listed)
	var segments struct {
		Segments []struct {
			ID string `json:"id"`
		} `json:"segments"`
	}
	require.NoError(t, json.Unmarshal(listed, &segments))
	require.Len(t, segments.Segments, 1)

	const members, writers = "admin manager member", "admin manager member service"
	const everyone = "admin manager member reader service"
	newPort := func(network, attributes string) string {
		return `{"port":{"network_id":"` + network + `","project_id":"` + project + `",` + attributes + `}}`
	}
	// {n} is a number that differs in every request.
	newSubnet := func(network, attributes string) string {
		return `{"subnet":{"network_id":"` + network + `","cidr":"172.16.{n}.0/24","ip_version":4,` + attributes + `}}`
	}
	newFloatingIP := func(attributes string) string {
		return `{"floatingip":{"floating_network_id":"` + external + `",` + attributes + `}}`
	}
	const post, put = http.MethodPost, http.MethodPut
	requests := 0
	for _, test := range []struct {
		name, method, path, body, allowed string
	}{
		{"port MAC", post, portsPath, newPort(own, `"mac_address":"02:00:00:00:00:{n}"`), writers},
		{"port device", post, portsPath, newPort(own, `"device_id":"d"`), "admin service"},
		{"port without a device", post, portsPath, newPort(own, `"device_id":"","device_owner":""`), writers},
		{"port host", post, portsPath, newPort(own, `"binding:host_id":""`), "admin service"},
		{"port profile", post, portsPath, newPort(own, `"binding:profile":{}`), "service"},
		{"port security", post, portsPath, newPort(own, `"port_security_enabled":true`), writers},
		{"port QoS policy", post, portsPath, newPort(own, `"qos_policy_id":"`+qos+`"`), members},
		{"port without a QoS policy", post, portsPath, newPort(own, `"qos_policy_id":null`), writers},
		{"shared network's port", post, portsPath, newPort(shared, `"name":"p"`), everyone},
		{"shared network's port of the default type", post, portsPath,
			newPort(shared, `"binding:vnic_type":"normal"`), everyone},
		{"shared network's port of another type", post, portsPath,
			newPort(shared, `"binding:vnic_type":"direct"`), writers},
		{"shared network's port MAC", post, portsPath,
			newPort(shared, `"mac_address":"02:00:00:00:01:{n}"`), "admin service"},
		{"shared network's subnet", post, portsPath,
			newPort(shared, `"fixed_ips":[{"subnet_id":"`+sharedSubnet+`"}]`), everyone},
		{"shared network's address", post, portsPath,
			newPort(shared, `"fixed_ips":[{"ip_address":"10.2.0.1{n}"}]`), "admin service"},
		{"new port MAC", put, portsPath + "/" + port, `{"port":{"mac_address":"02:00:00:00:02:{n}"}}`,
			"admin manager service"},
		{"new port address", put, portsPath + "/" + port,
			`{"port":{"fixed_ips":[{"subnet_id":"` + ownSubnet + `"}]}}`, writers},
		{"new port type", put, portsPath + "/" + port, `{"port":{"binding:vnic_type":"normal"}}`, writers},
		{"cleared port device", put, portsPath + "/" + port, `{"port":{"device_id":""}}`, "admin service"},
		{"cleared port QoS policy", put, portsPath + "/" + port, `{"port":{"qos_policy_id":null}}`, members},
		{"network sharing", put, networksPath + "/" + own, `{"network":{"shared":false}}`, "admin"},
		{"internal network", put, networksPath + "/" + own, `{"network":{"router:external":false}}`, "admin"},
		{"ordinary network", put, networksPath + "/" + own, `{"network":{"is_default":false}}`, "admin"},
		{"network MTU", put, networksPath + "/" + own, `{"network":{"mtu":1400}}`, members},
		{"network defaults", post, networksPath,
			`{"network":{"shared":false,"router:external":false,"is_default":false}}`, members},
		{"network QoS policy", post, networksPath, `{"network":{"qos_policy_id":"` + qos + `"}}`, members},
		{"subnet service types", post, networkPolicySubnetsPath,
			newSubnet(own, `"service_types":["compute:nova"]`), members},
		{"subnet segment", post, networkPolicySubnetsPath,
			newSubnet(routed, `"segment_id":"`+segments.Segments[0].ID+`"`), members},
		{"new subnet service types", put, networkPolicySubnetsPath + "/" + ownSubnet,
			`{"subnet":{"service_types":[]}}`, members},
		{"router availability", post, routersPath, `{"router":{"ha":true}}`, "admin"},
		{"router gateway", post, routersPath,
			`{"router":{"external_gateway_info":{"network_id":"` + external + `"}}}`, members},
		{"router gateway NAT", post, routersPath,
			`{"router":{"external_gateway_info":{"network_id":"` + external + `","enable_snat":true}}}`, "admin"},
		{"router default routes", post, routersPath, `{"router":{"enable_default_route_bfd":false}}`, "admin"},
		{"router gateway QoS policy", put, routersPath + "/" + router,
			`{"router":{"external_gateway_info":{"network_id":"` + external + `","qos_policy_id":"` + qos + `"}}}`,
			members},
		{"floating address", post, floatingIPsPath, newFloatingIP(`"floating_ip_address":"192.0.2.1{n}"`),
			"admin manager"},
		{"floating IP router", post, floatingIPsPath, newFloatingIP(`"router_id":"` + router + `"`), members},
		{"floating IP QoS policy", post, floatingIPsPath, newFloatingIP(`"qos_policy_id":"` + qos + `"`), members},
		{"group statefulness", put, securityGroupsPath + "/" + group, `{"security_group":{"stateful":true}}`, members},
	} {
		for _, role := range strings.Fields(everyone) {
			requests++
			body := strings.ReplaceAll(test.body, "{n}", fmt.Sprint(10+requests%90))

			status, response := networkPolicySend(t, instance, test.method, test.path, body, tokens[role])

			if strings.Contains(" "+test.allowed+" ", " "+role+" ") {
				assert.Contains(t, []int{http.StatusOK, http.StatusCreated}, status,
					"%s as %s: %s", test.name, role, response)
			} else {
				assert.Contains(t, []int{http.StatusForbidden, http.StatusNotFound}, status,
					"%s as %s: %s", test.name, role, response)
			}
		}
	}
}

// The core attributes come first, and then those of each extension in the order
// of its file, after the extensions it requires.
//
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/extensions.py#L340-L402
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/api/validators/multiprovidernet.py#L26-L45
func TestNetworkRefusalsNameTheAttributesInDefinitionOrderWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	member := owner.Token()
	reader := imagePolicyToken(t, instance, tokenProjectID(t, owner), "reader")
	network := createPolicyNetworkResource(t, instance, networksPath, `{"network":{}}`, member)
	router := createPolicyNetworkResource(t, instance, routersPath, `{"router":{}}`, member)
	const segments = "rule:create_network:segments"
	const gateways = "rule:add_external_gateways:external_gateways"

	for _, test := range []struct {
		name, method, path, body, token, rule string
	}{
		{"network", http.MethodPost, networksPath, `{"network":{"is_default":true,"provider:network_type":"geneve",` +
			`"port_security_enabled":false,"mtu":1400,"router:external":true,"shared":true}}`, member,
			"((((((rule:create_network and rule:create_network:shared) and rule:create_network:router:external) and " +
				"rule:create_network:mtu) and rule:create_network:port_security_enabled) and " +
				"rule:create_network:provider:network_type) and rule:create_network:is_default)"},
		{"segments", http.MethodPost, networksPath,
			`{"network":{"segments":[{"provider:network_type":"geneve"}]}}`, member,
			"(rule:create_network and (" + segments + " and (" + segments + ":provider:network_type and " +
				segments + ":provider:physical_network and " + segments + ":provider:segmentation_id)))"},
		{"port", http.MethodPost, portsPath, `{"port":{"network_id":"` + network + `","qos_policy_id":"` + network +
			`","port_security_enabled":true,"binding:profile":{},"binding:host_id":"h","binding:vnic_type":"direct"}}`,
			member, "(((((rule:create_port and rule:create_port:binding:vnic_type) and " +
				"rule:create_port:binding:host_id) and rule:create_port:binding:profile) and " +
				"rule:create_port:port_security_enabled) and rule:create_port:qos_policy_id)"},
		{"router", http.MethodPut, routersPath + "/" + router,
			`{"router":{"enable_default_route_ecmp":true,"ha":true,"external_gateway_info":{}}}`, member,
			"(((rule:update_router and (rule:update_router:external_gateway_info and ())) and " +
				"rule:update_router:ha) and rule:update_router:enable_default_route_ecmp)"},
		{"gateways", http.MethodPut, routersPath + "/" + router + "/add_external_gateways",
			`{"router":{"external_gateways":[{"enable_snat":true,"network_id":"` + externalNetworkID + `"}]}}`, member,
			"(rule:add_external_gateways and ((" + gateways + " and (" + gateways + ":network_id and " +
				gateways + ":enable_snat)) and (" + gateways + ":enable_snat and " + gateways + ":network_id)))"},
		{"subnet", http.MethodPost, networkPolicySubnetsPath, `{"subnet":{"network_id":"` + network +
			`","cidr":"10.1.0.0/24","ip_version":4,"service_types":["compute:nova"]}}`, reader, "rule:create_subnet"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, test.method, test.path, test.body, test.token)

			assert.Equal(t, http.StatusForbidden, status)
			assert.JSONEq(t, neutronPolicyRefusal(test.rule), string(body))
		})
	}
}
