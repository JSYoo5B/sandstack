package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The shapes were compared with the samples of the Networking API reference.
// Where they differ, Neutron's default ML2/OVN configuration decides: the
// samples are written by hand and show extensions that it does not load.
//
// https://github.com/openstack/neutron-lib/tree/0798dc5c39d7d4642365e76c0df04f93043c3062/api-ref/source/v2/samples
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/common/ovn/extensions.py
func TestNeutronResponseShapesWire(t *testing.T) {
	instance := startServer(t, "")
	owner := authenticate(t, instance)
	member, project := owner.Token(), tokenProjectID(t, owner)
	admin := issueAdminToken(t, instance, "").ID
	call := func(token, method, path, content string, want int) any {
		t.Helper()
		status, body := networkPolicySend(t, instance, method, networkPath+"/v2.0/"+path, content, token)
		require.Equal(t, want, status, "%s %s: %s", method, path, body)
		var decoded any
		require.NoError(t, json.Unmarshal(body, &decoded), "%s", body)
		return decoded
	}
	create := func(token, path, kind, attributes string) (any, string) {
		t.Helper()
		created := call(token, http.MethodPost, path, `{"`+kind+`":{`+attributes+`}}`, http.StatusCreated)
		return created, created.(map[string]any)[kind].(map[string]any)["id"].(string)
	}

	_, policy := create(admin, "qos/policies", "policy", `"name":"web","project_id":"`+project+`"`)
	rules := "qos/policies/" + policy
	limit, _ := create(admin, rules+"/bandwidth_limit_rules", "bandwidth_limit_rule", `"max_kbps":"10000"`)
	mark, _ := create(admin, rules+"/dscp_marking_rules", "dscp_marking_rule", `"dscp_mark":"26"`)
	networkCreate, network := create(member, "networks", "network", `"name":"web","qos_policy_id":"`+policy+`"`)
	_, vlan := create(admin, "networks", "network",
		`"provider:network_type":"vlan","provider:physical_network":"public","provider:segmentation_id":4`)
	_, segmented := create(admin, "networks", "network",
		`"provider:network_type":"vlan","provider:physical_network":"public","provider:segmentation_id":5`)
	segment, _ := create(admin, "segments", "segment",
		`"network_id":"`+segmented+`","network_type":"vlan","physical_network":"public","segmentation_id":2000`)
	_, multiple := create(admin, "networks", "network", `"segments":[`+
		`{"provider:network_type":"vlan","provider:physical_network":"public","provider:segmentation_id":2},`+
		`{"provider:network_type":"vlan","provider:physical_network":"public","provider:segmentation_id":3}]`)
	_, subnet := create(member, "subnets", "subnet", `"network_id":"`+network+`","ip_version":4,"cidr":"10.0.0.0/24"`)
	poolCreate, pool := create(admin, "subnetpools", "subnetpool",
		`"name":"web","prefixes":["192.168.0.0/16"],"default_prefixlen":25,"shared":"false"`)
	poolShow := call(admin, http.MethodGet, "subnetpools/"+pool, "", http.StatusOK)
	onboarded := call(admin, http.MethodPut, "subnetpools/"+pool+"/onboard_network_subnets",
		`{"network_id":"`+network+`"}`, http.StatusOK)
	scope, _ := create(admin, "address-scopes", "address_scope", `"name":"web","ip_version":4`)
	_, addresses := create(member, "address-groups", "address_group", `"name":"web","addresses":["10.0.2.100/32"]`)
	_, group := create(member, "security-groups", "security_group", `"name":"web"`)
	groupRule, _ := create(member, "security-group-rules", "security_group_rule", `"security_group_id":"`+group+
		`","direction":"ingress","protocol":"tcp","port_range_min":"80","port_range_max":"80","remote_address_group_id":"`+
		addresses+`"`)
	defaultRule, _ := create(admin, "default-security-group-rules", "default_security_group_rule",
		`"direction":"ingress","protocol":"tcp","port_range_min":"80","port_range_max":"80",`+
			`"used_in_default_sg":false,"used_in_non_default_sg":true`)
	_, port := create(member, "ports", "port", `"network_id":"`+network+`","qos_policy_id":"`+policy+
		`","allowed_address_pairs":[{"ip_address":"12.12.11.12","mac_address":"fa:14:2a:b3:cb:f0"}],`+
		`"extra_dhcp_opts":[{"opt_name":"mtu","opt_value":"1400"}]`)
	_, child := create(member, "ports", "port", `"network_id":"`+network+`"`)
	_, internal := create(member, "ports", "port",
		`"network_id":"`+network+`","fixed_ips":[{"ip_address":"10.0.0.20"}]`)
	_, bound := create(admin, "ports", "port",
		`"network_id":"`+network+`","device_owner":"compute:nova","binding:host_id":"sandstack"`)
	_, trunk := create(member, "trunks", "trunk", `"port_id":"`+port+`"`)
	subports := call(member, http.MethodPut, "trunks/"+trunk+"/add_subports",
		`{"sub_ports":[{"port_id":"`+child+`","segmentation_type":"vlan","segmentation_id":44}]}`, http.StatusOK)
	_, router := create(member, "routers", "router", `"external_gateway_info":{"network_id":"`+externalNetworkID+`"}`)
	attached := call(member, http.MethodPut, "routers/"+router+"/add_router_interface",
		`{"subnet_id":"`+subnet+`"}`, http.StatusOK)
	routed := call(member, http.MethodPut, "routers/"+router+"/add_extraroutes",
		`{"router":{"routes":[{"destination":"10.0.3.0/24","nexthop":"10.0.0.13"}]}}`, http.StatusOK)
	_, associated := create(member, "floatingips", "floatingip",
		`"floating_network_id":"`+externalNetworkID+`","port_id":"`+port+`"`)
	_, forwarding := create(member, "floatingips", "floatingip", `"floating_network_id":"`+externalNetworkID+`"`)
	forwarded, _ := create(member, "floatingips/"+forwarding+"/port_forwardings", "port_forwarding",
		`"protocol":"tcp","internal_ip_address":"10.0.0.20","internal_port":25,"external_port":2230,`+
			`"internal_port_id":"`+internal+`"`)
	access, _ := create(member, "rbac-policies", "rbac_policy", `"action":"access_as_shared",`+
		`"object_type":"network","object_id":"`+network+`","target_tenant":"0670b690f27e47a58b6a479d26004715"`)
	flavor, _ := create(admin, "flavors", "flavor", `"service_type":"L3_ROUTER_NAT","name":"web"`)
	profile, _ := create(admin, "service_profiles", "service_profile", `"metainfo":"{'foo': 'bar'}"`)
	tags := call(member, http.MethodPost, "networks/"+network+"/tags", `{"tags":["red","blue"]}`, http.StatusOK)
	quota := call(admin, http.MethodPut, "quotas/"+project,
		`{"quota":{"network":10,"subnetpool":-1,"check_limit":"True","force":"False"}}`, http.StatusOK)

	for name, shape := range map[string]struct {
		response any
		want     string
	}{
		"bandwidth limit rule create": {limit, `{bandwidth_limit_rule:{direction:string id:string max_burst_kbps:number max_kbps:number}}`},
		"DSCP marking rule create":    {mark, `{dscp_marking_rule:{dscp_mark:number id:string}}`},
		"network create": {networkCreate, `{network:{admin_state_up:bool availability_zone_hints:[] availability_zones:[] ` +
			`created_at:string description:string id:string ipv4_address_scope:null ipv6_address_scope:null ` +
			`is_default:bool l2_adjacency:bool mtu:number name:string port_security_enabled:bool ` +
			`project_id:string qinq:bool qos_policy_id:string revision_number:number router:external:bool ` +
			`shared:bool status:string subnets:[] tags:[] tenant_id:string updated_at:string ` +
			`vlan_transparent:bool}}`},
		"segment create": {segment, `{segment:{created_at:string description:string id:string name:null network_id:string ` +
			`network_type:string physical_network:string revision_number:number segmentation_id:number ` +
			`updated_at:string}}`},
		"subnet pool create": {poolCreate, `{subnetpool:{address_scope_id:null created_at:string default_prefixlen:string ` +
			`default_quota:null description:string id:string ip_version:number is_default:bool ` +
			`max_prefixlen:string min_prefixlen:string name:string prefixes:[string] project_id:string ` +
			`revision_number:number shared:bool tags:[] tenant_id:string updated_at:string}}`},
		"subnet pool show": {poolShow, `{subnetpool:{address_scope_id:null created_at:string default_prefixlen:string ` +
			`default_quota:null description:string id:string ip_version:number is_default:bool ` +
			`max_prefixlen:string min_prefixlen:string name:string prefixes:[string] project_id:string ` +
			`revision_number:number shared:bool tags:[] tenant_id:string updated_at:string}}`},
		"subnet onboard": {onboarded, `[{cidr:string id:string}]`},
		"address scope create": {scope, `{address_scope:{id:string ip_version:number name:string project_id:string shared:bool ` +
			`tenant_id:string}}`},
		"security group rule create": {groupRule, `{security_group_rule:{belongs_to_default_sg:bool created_at:string description:string ` +
			`direction:string ethertype:string id:string normalized_cidr:null port_range_max:number ` +
			`port_range_min:number project_id:string protocol:string remote_address_group_id:string ` +
			`remote_group_id:null remote_ip_prefix:null revision_number:number security_group_id:string ` +
			`tenant_id:string updated_at:string}}`},
		"default security group rule create": {defaultRule, `{default_security_group_rule:{description:string direction:string ethertype:string id:string ` +
			`port_range_max:number port_range_min:number protocol:string remote_address_group_id:null ` +
			`remote_group_id:null remote_ip_prefix:null used_in_default_sg:bool used_in_non_default_sg:bool}}`},
		"trunk subport add": {subports, `{admin_state_up:bool created_at:string description:string id:string name:string port_id:string ` +
			`project_id:string revision_number:number status:string sub_ports:[{port_id:string ` +
			`segmentation_id:number segmentation_type:string}] tags:[] tenant_id:string updated_at:string}`},
		"router interface add": {attached, `{id:string network_id:string port_id:string project_id:string subnet_id:string ` +
			`subnet_ids:[string]}`},
		"router route add": {routed, `{router:{admin_state_up:bool availability_zone_hints:[] availability_zones:[] created_at:string ` +
			`description:string distributed:bool enable_default_route_bfd:bool ` +
			`enable_default_route_ecmp:bool enable_snat:bool external_gateway_info:{enable_snat:bool ` +
			`external_fixed_ips:[{ip_address:string subnet_id:string}] network_id:string} ` +
			`external_gateways:[{external_fixed_ips:[{ip_address:string subnet_id:string}] ` +
			`network_id:string}] flavor_id:null gw_port_id:string ha:bool ha_vr_id:number id:string ` +
			`name:string project_id:string revision_number:number routes:[{destination:string ` +
			`nexthop:string}] status:string tags:[] tenant_id:string updated_at:string}}`},
		"port forwarding create": {forwarded, `{port_forwarding:{description:string external_port:number external_port_range:string id:string ` +
			`internal_ip_address:string internal_port:number internal_port_id:string ` +
			`internal_port_range:string protocol:string}}`},
		"RBAC policy create": {access, `{rbac_policy:{action:string id:string object_id:string object_type:string project_id:string ` +
			`target_tenant:string tenant_id:string}}`},
		"flavor create": {flavor, `{flavor:{description:string enabled:bool id:string name:string service_profiles:[] ` +
			`service_type:string}}`},
		"service profile create": {profile, `{service_profile:{description:string driver:string enabled:bool id:string metainfo:string}}`},
		"tags create":            {tags, `{tags:[string]}`},
		"quota update": {quota, `{quota:{floatingip:number network:number port:number rbac_policy:number router:number ` +
			`router_route:number security_group:number security_group_rule:number subnet:number ` +
			`subnetpool:number trunk:number}}`},
	} {
		assert.Equal(t, shape.want, jsonShape(shape.response), name)
	}

	for _, test := range []struct{ token, path, want string }{
		{admin, "networks/" + vlan, `{network:{admin_state_up:bool availability_zone_hints:[] availability_zones:[] ` +
			`created_at:string description:string id:string ipv4_address_scope:null ipv6_address_scope:null ` +
			`l2_adjacency:bool mtu:number name:string port_security_enabled:bool project_id:string ` +
			`provider:network_type:string provider:physical_network:string provider:segmentation_id:number ` +
			`qinq:bool qos_policy_id:null revision_number:number router:external:bool shared:bool ` +
			`status:string subnets:[] tags:[] tenant_id:string updated_at:string vlan_transparent:bool}}`},
		{admin, "networks/" + multiple, `{network:{admin_state_up:bool availability_zone_hints:[] availability_zones:[] ` +
			`created_at:string description:string id:string ipv4_address_scope:null ipv6_address_scope:null ` +
			`l2_adjacency:bool mtu:number name:string port_security_enabled:bool project_id:string qinq:bool ` +
			`qos_policy_id:null revision_number:number router:external:bool ` +
			`segments:[{provider:network_type:string provider:physical_network:string ` +
			`provider:segmentation_id:number}] shared:bool status:string subnets:[] tags:[] tenant_id:string ` +
			`updated_at:string vlan_transparent:bool}}`},
		{member, "subnets/" + subnet, `{subnet:{allocation_pools:[{end:string start:string}] cidr:string created_at:string ` +
			`description:string dns_nameservers:[] dns_publish_fixed_ip:bool enable_dhcp:bool ` +
			`gateway_ip:string host_routes:[] id:string ip_version:number ipv6_address_mode:null ` +
			`ipv6_ra_mode:null name:string network_id:string project_id:string revision_number:number ` +
			`router:external:bool service_types:[] subnetpool_id:string tags:[] tenant_id:string ` +
			`updated_at:string}}`},
		{member, "address-groups/" + addresses, `{address_group:{addresses:[string] created_at:string description:string id:string name:string ` +
			`project_id:string revision_number:number tenant_id:string updated_at:string}}`},
		{member, "security-groups/" + group, `{security_group:{created_at:string description:string id:string name:string project_id:string ` +
			`revision_number:number security_group_rules:[{belongs_to_default_sg:bool created_at:string ` +
			`description:null direction:string ethertype:string id:string normalized_cidr:null ` +
			`port_range_max:null port_range_min:null project_id:string protocol:null ` +
			`remote_address_group_id:null remote_group_id:null remote_ip_prefix:null revision_number:number ` +
			`security_group_id:string standard_attr_id:number tags:[] tenant_id:string updated_at:string} | ` +
			`{belongs_to_default_sg:bool created_at:string description:string direction:string ` +
			`ethertype:string id:string normalized_cidr:null port_range_max:number port_range_min:number ` +
			`project_id:string protocol:string remote_address_group_id:string remote_group_id:null ` +
			`remote_ip_prefix:null revision_number:number security_group_id:string standard_attr_id:number ` +
			`tags:[] tenant_id:string updated_at:string}] shared:bool stateful:bool tags:[] tenant_id:string ` +
			`updated_at:string}}`},
		{admin, "ports/" + port, `{port:{admin_state_up:bool allowed_address_pairs:[{ip_address:string mac_address:string}] ` +
			`binding:host_id:string binding:profile:{} binding:vif_details:{} binding:vif_type:string ` +
			`binding:vnic_type:string created_at:string description:string device_id:string ` +
			`device_owner:string extra_dhcp_opts:[{ip_version:number opt_name:string opt_value:string}] ` +
			`fixed_ips:[{ip_address:string subnet_id:string}] id:string ip_allocation:string ` +
			`mac_address:string name:string network_id:string port_security_enabled:bool project_id:string ` +
			`qos_network_policy_id:string qos_policy_id:string resource_request:null revision_number:number ` +
			`security_groups:[string] status:string tags:[] tenant_id:string ` +
			`trunk_details:{sub_ports:[{mac_address:string port_id:string segmentation_id:number ` +
			`segmentation_type:string}] trunk_id:string} updated_at:string}}`},
		{admin, "ports/" + bound + "/bindings", `{bindings:[{host:string profile:{} status:string vif_details:{bridge_name:string ` +
			`connectivity:string datapath_type:string ovs_create_tap:bool port_filter:bool} vif_type:string ` +
			`vnic_type:string}]}`},
		{member, "trunks/" + trunk + "/get_subports", `{sub_ports:[{port_id:string segmentation_id:number segmentation_type:string}]}`},
		{admin, "routers/" + router, `{router:{admin_state_up:bool availability_zone_hints:[] availability_zones:[] created_at:string ` +
			`description:string enable_default_route_bfd:bool enable_default_route_ecmp:bool ` +
			`enable_snat:bool external_gateway_info:{enable_snat:bool external_fixed_ips:[{ip_address:string ` +
			`subnet_id:string}] network_id:string} ` +
			`external_gateways:[{external_fixed_ips:[{ip_address:string subnet_id:string}] ` +
			`network_id:string}] flavor_id:null ha:bool id:string name:string project_id:string ` +
			`revision_number:number routes:[{destination:string nexthop:string}] status:string tags:[] ` +
			`tenant_id:string updated_at:string}}`},
		{member, "floatingips/" + associated, `{floatingip:{created_at:string description:string dns_domain:string dns_name:string ` +
			`fixed_ip_address:string floating_ip_address:string floating_network_id:string id:string ` +
			`port_details:{admin_state_up:bool device_id:string device_owner:string mac_address:string ` +
			`name:string network_id:string status:string} port_forwardings:[] port_id:string ` +
			`project_id:string qos_network_policy_id:null qos_policy_id:null revision_number:number ` +
			`router_id:string status:string tags:[] tenant_id:string updated_at:string}}`},
		{member, "floatingip_pools", `{floatingip_pools:[{cidr:string network_id:string project_id:string subnet_id:string ` +
			`subnet_name:string tenant_id:string}]}`},
		{admin, "network-ip-availabilities/" + network, `{network_ip_availability:{ip_availability_details:{total_ips_in_allocation_pool:number ` +
			`total_ips_in_subnet:number used_ips_in_allocation_pool:number used_ips_in_subnet:number} ` +
			`network_id:string network_name:string project_id:string subnet_ip_availability:[{cidr:string ` +
			`ip_availability_details:{total_ips_in_allocation_pool:number total_ips_in_subnet:number ` +
			`used_ips_in_allocation_pool:number used_ips_in_subnet:number} ip_version:number ` +
			`subnet_id:string subnet_name:string total_ips:number used_ips:number}] tenant_id:string ` +
			`total_ips:number used_ips:number}}`},
		{member, "quotas/" + project + "/details.json", `{quota:{floatingip:{limit:number reserved:number used:number} network:{limit:number ` +
			`reserved:number used:number} port:{limit:number reserved:number used:number} ` +
			`rbac_policy:{limit:number reserved:number used:number} router:{limit:number reserved:number ` +
			`used:number} router_route:{limit:number reserved:number used:number} ` +
			`security_group:{limit:number reserved:number used:number} security_group_rule:{limit:number ` +
			`reserved:number used:number} subnet:{limit:number reserved:number used:number} ` +
			`subnetpool:{limit:number reserved:number used:number} trunk:{limit:number reserved:number ` +
			`used:number}}}`},
		{member, "networks/" + network + "/tags", `{tags:[string]}`},
		{admin, "networks/" + network + "/dhcp-agents", `{agents:[{admin_state_up:bool agent_type:string alive:bool availability_zone:string ` +
			`binary:string configurations:{dhcp_driver:string} created_at:string description:null ` +
			`ha_chassis_priority:null heartbeat_timestamp:string host:string id:string resource_versions:{} ` +
			`resources_synced:null started_at:string topic:string}]}`},
		{admin, "routers/" + router + "/l3-agents", `{agents:[{admin_state_up:bool agent_type:string alive:bool availability_zone:string ` +
			`binary:string configurations:{bridge-mappings:string chassis_name:string} created_at:string ` +
			`description:string ha_chassis_priority:number heartbeat_timestamp:string host:string id:string ` +
			`resource_versions:{} resources_synced:null started_at:string topic:string}]}`},
		{admin, "agents?agent_type=DHCP%20agent", `{agents:[{admin_state_up:bool agent_type:string alive:bool availability_zone:string ` +
			`binary:string configurations:{dhcp_driver:string} created_at:string description:null ` +
			`heartbeat_timestamp:string host:string id:string started_at:string topic:string}]}`},
		{admin, "availability_zones", `{availability_zones:[{name:string resource:string state:string}]}`},
		{admin, "qos/rule-types/bandwidth_limit", `{rule_type:{drivers:[{name:string supported_parameters:[{parameter_name:string ` +
			`parameter_type:string parameter_values:[string]} | {parameter_name:string parameter_type:string ` +
			`parameter_values:{end:number start:number}}]}] type:string}}`},
		{member, "extensions/router", `{extension:{alias:string description:string links:[] name:string updated:string}}`},
	} {
		assert.Equal(t, test.want, jsonShape(call(test.token, http.MethodGet, test.path, "", http.StatusOK)), test.path)
	}
}
