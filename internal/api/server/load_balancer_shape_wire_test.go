package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// shape writes a decoded JSON value as its keys and types. A list is described
// by its first entry.
func shape(value any) string {
	switch given := value.(type) {
	case nil:
		return "null"
	case map[string]any:
		fields := []string{}
		for name, field := range given {
			fields = append(fields, name+":"+shape(field))
		}
		slices.Sort(fields)
		return "{" + strings.Join(fields, " ") + "}"
	case []any:
		if len(given) == 0 {
			return "[]"
		}
		return "[" + shape(given[0]) + "]"
	default:
		return map[string]string{"string": "text", "float64": "number", "bool": "bool"}[fmt.Sprintf("%T", value)]
	}
}

// assertShape compares a value with JSON fields whose values only show a type.
func assertShape(t *testing.T, fields string, value any, name string) {
	t.Helper()
	var expected any
	require.NoError(t, json.Unmarshal([]byte("{"+fields+"}"), &expected), name)
	assert.Equal(t, shape(expected), shape(value), name)
}

// The keys were compared with the samples in Octavia's API reference and, where
// those are outdated, with its response types.
// https://github.com/openstack/octavia/tree/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/api-ref/source/v2/examples
// https://github.com/openstack/octavia/tree/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/types
func TestLoadBalancerResponseShapes(t *testing.T) {
	const (
		unnamed = `"admin_state_up":true,"created_at":"","id":"","operating_status":"","project_id":"",` +
			`"provisioning_status":"","tags":[],"tenant_id":"","updated_at":"",`
		common = unnamed + `"name":"",`
		tls    = `"alpn_protocols":null,"tls_ciphers":null,"tls_versions":null,`
		status = `"id":"","name":"","operating_status":"","provisioning_status":""`
		ids    = `[{"id":""}]`
	)
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	// Numbers may be sent as text, as the samples do.
	created := caller.create(t, loadBalancerPath+"/loadbalancers", "loadbalancer", fmt.Sprintf(
		`{"loadbalancer":{"vip_subnet_id":%q,"listeners":[{"protocol":"HTTP","protocol_port":"80",
			"default_pool":{"name":"web","protocol":"HTTP","lb_algorithm":"ROUND_ROBIN",
				"session_persistence":{"type":"APP_COOKIE","cookie_name":"session"},
				"members":[{"address":"192.0.2.16","protocol_port":"80","weight":"20"}],
				"healthmonitor":{"type":"HTTP","delay":"3","timeout":"1","max_retries":"2","http_version":1.1}},
			"l7policies":[{"action":"REDIRECT_TO_URL","redirect_url":"https://www.example.com/",
				"rules":[{"type":"PATH","compare_type":"STARTS_WITH","value":"/a"}]}]}]}}`, caller.subnet(t)))
	child := func(parent map[string]any, name string) map[string]any {
		entries, _ := parent[name].([]any)
		require.NotEmpty(t, entries, name)
		return entries[0].(map[string]any)
	}
	listener, pool := child(created, "listeners"), child(created, "pools")
	policy := child(listener, "l7policies")
	monitor := pool["healthmonitor"].(map[string]any)
	path := func(collection string, resource map[string]any) string {
		return "/" + collection + "/" + resource["id"].(string)
	}
	quota := func(limit string) string {
		return strings.ReplaceAll(`"project_id":"","tenant_id":"","loadbalancer":N,"load_balancer":N,"listener":N,`+
			`"pool":N,"member":N,"healthmonitor":N,"health_monitor":N,"l7policy":N,"l7rule":N`, "N", limit)
	}

	for target, fields := range map[string]string{
		path("loadbalancers", created): common + `"additional_vips":[],"availability_zone":null,"description":"",` +
			`"flavor_id":null,"provider":"","vip_address":"","vip_network_id":"","vip_port_id":"",` +
			`"vip_qos_policy_id":null,"vip_sg_ids":[],"vip_subnet_id":"","vip_vnic_type":"",` +
			`"listeners":` + ids + `,"pools":` + ids,
		path("listeners", listener): common + tls + `"allowed_cidrs":null,"client_authentication":"",` +
			`"client_ca_tls_container_ref":null,"client_crl_container_ref":null,"connection_limit":0,` +
			`"default_pool_id":"","default_tls_container_ref":null,"description":"","hsts_include_subdomains":true,` +
			`"hsts_max_age":null,"hsts_preload":true,"insert_headers":{},"protocol":"","protocol_port":0,` +
			`"sni_container_refs":[],"timeout_client_data":0,"timeout_member_connect":0,"timeout_member_data":0,` +
			`"timeout_tcp_inspect":0,"l7policies":` + ids + `,"loadbalancers":` + ids,
		path("pools", pool): common + tls + `"ca_tls_container_ref":null,"crl_container_ref":null,` +
			`"description":"","healthmonitor_id":"","lb_algorithm":"","protocol":"","session_persistence":` +
			`{"cookie_name":"","persistence_granularity":null,"persistence_timeout":null,"type":""},` +
			`"tls_container_ref":null,"tls_enabled":true,"listeners":` + ids + `,"loadbalancers":` + ids +
			`,"members":` + ids,
		path("pools", pool) + path("members", child(pool, "members")): common + `"address":"","backup":true,` +
			`"monitor_address":null,"monitor_port":null,"protocol_port":0,"subnet_id":null,"vnic_type":"","weight":0`,
		path("healthmonitors", monitor): common + `"delay":0,"domain_name":null,"expected_codes":"",` +
			`"http_method":"","http_version":0,"max_retries":0,"max_retries_down":0,"timeout":0,"type":"",` +
			`"url_path":"","pools":` + ids,
		path("l7policies", policy): common + `"action":"","description":"","listener_id":"","position":0,` +
			`"redirect_http_code":0,"redirect_pool_id":null,"redirect_prefix":null,"redirect_url":"","rules":` + ids,
		path("l7policies", policy) + path("rules", child(policy, "rules")): unnamed + `"compare_type":"",` +
			`"invert":true,"key":null,"type":"","value":""`,
		path("loadbalancers", created) + "/stats": `"active_connections":0,"bytes_in":0,"bytes_out":0,` +
			`"request_errors":0,"total_connections":0`,
		path("loadbalancers", created) + "/status": `"loadbalancer":{` + status + `,"listeners":[{` + status +
			`,"pools":[{` + status + `,"health_monitor":{"type":"",` + status +
			`},"members":[{"address":"","protocol_port":0,` + status + `}]}]}]}`,
		"/quotas/" + created["project_id"].(string): quota("0"),
	} {
		code, answer := caller.send(t, http.MethodGet, loadBalancerPath+target, "")
		require.Equal(t, http.StatusOK, code, target)
		require.Len(t, answer, 1, target)
		for _, inner := range answer {
			assertShape(t, fields, inner, target)
		}
	}
	// A list of quotas shows limits that nobody has set as null.
	_, listed := caller.send(t, http.MethodGet, loadBalancerPath+"/quotas", "")
	assertShape(t, quota("null"), child(listed, "quotas"), "/quotas")
}

func TestLoadBalancerQuotaCanBeUnset(t *testing.T) {
	instance := startLoadBalancerServer(t)
	admin := loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID}
	const path = loadBalancerPath + "/quotas/tenant"

	_, limited := admin.send(t, http.MethodPut, path, `{"quota":{"pool":3}}`)
	_, listed := admin.send(t, http.MethodGet, loadBalancerPath+"/quotas", "")
	_, unset := admin.send(t, http.MethodPut, path, `{"quota":{"pool":null}}`)

	assert.EqualValues(t, 3, limited["quota"].(map[string]any)["pool"])
	assert.EqualValues(t, -1, limited["quota"].(map[string]any)["listener"])
	record := listed["quotas"].([]any)[0].(map[string]any)
	assert.EqualValues(t, 3, record["pool"])
	assert.Nil(t, record["listener"])
	assert.EqualValues(t, -1, unset["quota"].(map[string]any)["pool"])
}
