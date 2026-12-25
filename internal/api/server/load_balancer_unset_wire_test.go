package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The unset commands of python-octaviaclient send null for each named attribute.
// https://github.com/openstack/python-octaviaclient/blob/e55639af0a28791ab9a2f247973eeb83c53b2532/octaviaclient/osc/v2/utils.py#L774-L781
func TestLoadBalancerClearsWhatTheClientUnsets(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	child := func(path, wrapper, attributes string) string {
		return path + "/" + caller.create(t, loadBalancerPath+path, wrapper,
			fmt.Sprintf(`{%q:{%s}}`, wrapper, attributes))["id"].(string)
	}
	parent := fmt.Sprintf(`"loadbalancer_id":%q,"name":"web","description":"front",`, balancer)
	listener := child("/listeners", "listener", parent+`"protocol":"HTTP","protocol_port":80,`+
		`"connection_limit":5,"timeout_client_data":1,"allowed_cidrs":["192.0.2.0/24"],`+
		`"insert_headers":{"X-Forwarded-For":"true"}`)
	pool := child("/pools", "pool", parent+`"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN",`+
		`"tls_enabled":true,"alpn_protocols":["h2"],"tls_versions":["TLSv1.3"],`+
		`"session_persistence":{"type":"SOURCE_IP"}`)
	member := child(pool+"/members", "member", `"name":"web","address":"192.0.2.9","protocol_port":80,`+
		`"weight":5,"backup":true,"monitor_address":"192.0.2.10","monitor_port":81`)
	monitor := child("/healthmonitors", "healthmonitor", fmt.Sprintf(`"pool_id":%q,"name":"web","type":"HTTP",`,
		strings.TrimPrefix(pool, "/pools/"))+`"delay":1,"timeout":1,"max_retries":1,"max_retries_down":1,`+
		`"http_method":"HEAD","url_path":"/live","expected_codes":"204",`+
		`"http_version":1.1,"domain_name":"www.example.com"`)
	policy := child("/l7policies", "l7policy", fmt.Sprintf(`"listener_id":%q,"name":"web","description":"front",`,
		strings.TrimPrefix(listener, "/listeners/"))+
		`"action":"REDIRECT_TO_URL","redirect_url":"http://example.com","redirect_http_code":307`)
	rule := child(policy+"/rules", "rule", `"type":"PATH","compare_type":"EQUAL_TO","value":"/a","invert":true`)

	for _, test := range []struct {
		path, wrapper string
		cleared       map[string]any
	}{
		{"/loadbalancers/" + balancer, "loadbalancer", map[string]any{
			"name": "", "description": "", "vip_qos_policy_id": nil, "vip_sg_ids": []any{},
		}},
		{listener, "listener", map[string]any{
			"name": "", "description": "", "connection_limit": -1.0, "default_pool_id": nil,
			"default_tls_container_ref": nil, "sni_container_refs": []any{}, "insert_headers": map[string]any{},
			"timeout_client_data": 50000.0, "timeout_member_connect": 5000.0, "timeout_member_data": 50000.0,
			"timeout_tcp_inspect": 0.0, "client_ca_tls_container_ref": nil, "client_crl_container_ref": nil,
			"allowed_cidrs": nil, "alpn_protocols": []any{"h2", "http/1.1", "http/1.0"},
			"tls_versions": []any{"TLSv1.2", "TLSv1.3"}, "hsts_max_age": nil,
			"hsts_include_subdomains": false, "hsts_preload": false,
		}},
		{pool, "pool", map[string]any{
			"name": "", "description": "", "tls_container_ref": nil, "ca_tls_container_ref": nil,
			"crl_container_ref": nil, "session_persistence": nil, "alpn_protocols": nil,
			"tls_versions": []any{"TLSv1.2", "TLSv1.3"},
		}},
		{member, "member", map[string]any{
			"name": "", "weight": 1.0, "backup": false, "monitor_address": nil, "monitor_port": nil,
		}},
		{monitor, "healthmonitor", map[string]any{
			"name": "", "http_version": nil, "domain_name": nil, "http_method": "GET", "url_path": "/",
			"expected_codes": "200", "max_retries_down": 3.0,
		}},
		{policy, "l7policy", map[string]any{"name": "", "description": "", "redirect_http_code": nil}},
		{rule, "rule", map[string]any{"invert": false, "key": nil}},
	} {
		for name, value := range test.cleared {
			t.Run(test.wrapper+" "+name, func(t *testing.T) {
				status, answer := caller.send(t, http.MethodPut, loadBalancerPath+test.path,
					fmt.Sprintf(`{%q:{%q:null}}`, test.wrapper, name))

				assert.Equal(t, http.StatusOK, status, "%v", answer)
				assert.Equal(t, value, caller.show(t, loadBalancerPath+test.path, test.wrapper)[name])
			})
		}
	}
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/health_monitor.py#L317-L330
func TestLoadBalancerChecksAClearedMonitorDomainAgainstTheStoredOne(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	const lowVersion = "http_version 1.0 is not a valid option for health monitors HTTP 1.1 domain name health check"
	for name, test := range map[string]struct {
		attributes            string
		status                int
		fault, version, named any
	}{
		"version alone":           {`"http_version":null`, http.StatusOK, nil, nil, "www.example.com"},
		"name alone":              {`"domain_name":null`, http.StatusOK, nil, 1.1, nil},
		"name with a new version": {`"domain_name":null,"http_version":1.0`, http.StatusBadRequest, lowVersion, 1.1, "www.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			pool := caller.create(t, loadBalancerPath+"/pools", "pool", fmt.Sprintf(
				`{"pool":{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}}`, balancer))
			path := loadBalancerPath + "/healthmonitors/" + caller.create(t, loadBalancerPath+"/healthmonitors",
				"healthmonitor", fmt.Sprintf(`{"healthmonitor":{"pool_id":%q,"type":"HTTP","delay":1,"timeout":1,`+
					`"max_retries":1,"http_version":1.1,"domain_name":"www.example.com"}}`, pool["id"]))["id"].(string)

			status, answer := caller.send(t, http.MethodPut, path, `{"healthmonitor":{`+test.attributes+`}}`)
			current := caller.show(t, path, "healthmonitor")

			assert.Equal(t, test.status, status)
			assert.Equal(t, test.fault, answer["faultstring"])
			assert.Equal(t, test.version, current["http_version"])
			assert.Equal(t, test.named, current["domain_name"])
		})
	}
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/listener.py#L511-L519
func TestLoadBalancerClearsClientAuthenticationOnlyWithAClientCA(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	create := func(port int, attributes string) string {
		return loadBalancerPath + "/listeners/" + caller.create(t, loadBalancerPath+"/listeners", "listener", fmt.Sprintf(
			`{"listener":{"loadbalancer_id":%q,"protocol":"TERMINATED_HTTPS","protocol_port":%d,`+
				`"default_tls_container_ref":%q%s}}`, balancer, port, absentID, attributes))["id"].(string)
	}
	without := create(443, "")
	with := create(8443, fmt.Sprintf(`,"client_ca_tls_container_ref":%q,"client_authentication":"MANDATORY"`, absentID))

	refused, answer := caller.send(t, http.MethodPut, without, `{"listener":{"client_authentication":null}}`)
	cleared, _ := caller.send(t, http.MethodPut, with, `{"listener":{"client_authentication":null}}`)

	assert.Equal(t, http.StatusBadRequest, refused)
	assert.Equal(t, "Validation failure: Client authentication setting None requires a client CA container reference.",
		answer["faultstring"])
	assert.Equal(t, http.StatusOK, cleared)
	assert.Equal(t, "NONE", caller.show(t, with, "listener")["client_authentication"])
}
