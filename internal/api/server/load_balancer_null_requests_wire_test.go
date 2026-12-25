package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const nullClientAuthentication = "Validation failure: Client authentication setting None requires " +
	"a client CA container reference."

// The default of client_authentication replaces a missing value, not a null.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/listener.py#L259-L267
func TestLoadBalancerNeedsAClientCAForANullClientAuthentication(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	create := func(attributes string) (int, map[string]any) {
		return caller.send(t, http.MethodPost, loadBalancerPath+"/listeners", fmt.Sprintf(
			`{"listener":{"loadbalancer_id":%q,"client_authentication":null,%s}}`, balancer, attributes))
	}

	without, refused := create(`"protocol":"HTTP","protocol_port":80`)
	with, created := create(fmt.Sprintf(`"protocol":"TERMINATED_HTTPS","protocol_port":443,`+
		`"default_tls_container_ref":%q,"client_ca_tls_container_ref":%q`, absentID, absentID))

	assert.Equal(t, http.StatusBadRequest, without)
	assert.Equal(t, nullClientAuthentication, refused["faultstring"])
	require.Equal(t, http.StatusCreated, with, "%v", created)
	assert.Equal(t, "NONE", created["listener"].(map[string]any)["client_authentication"])
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/models.py#L565
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/models.py#L617-L618
func TestLoadBalancerKeepsTheNullsOfANewListener(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)

	listener := caller.create(t, loadBalancerPath+"/listeners", "listener", fmt.Sprintf(
		`{"listener":{"loadbalancer_id":%q,"protocol":"HTTP","protocol_port":80,"connection_limit":null,`+
			`"hsts_include_subdomains":null,"hsts_preload":null,"timeout_client_data":null}}`, balancer))
	path := loadBalancerPath + "/listeners/" + listener["id"].(string)
	stored := caller.show(t, path, "listener")
	status, _ := caller.send(t, http.MethodPut, path,
		`{"listener":{"connection_limit":null,"hsts_include_subdomains":null,"hsts_preload":null}}`)
	updated := caller.show(t, path, "listener")

	for _, name := range []string{"connection_limit", "hsts_include_subdomains", "hsts_preload"} {
		assert.Contains(t, stored, name)
		assert.Nil(t, stored[name], name)
	}
	assert.Equal(t, 50000.0, stored["timeout_client_data"])
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, -1.0, updated["connection_limit"])
	assert.Equal(t, false, updated["hsts_include_subdomains"])
	assert.Equal(t, false, updated["hsts_preload"])
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/repositories.py#L105-L117
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/repositories.py#L1122-L1125
func TestLoadBalancerKeepsTagsThatAnUpdateGivesAsNull(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	listener := "/listeners/" + caller.listener(t, balancer, 80)
	pool := "/pools/" + caller.pool(t, balancer)
	const address = `"address":"192.0.2.9","protocol_port":80`
	child := func(path, wrapper, attributes string) string {
		return path + "/" + caller.create(t, loadBalancerPath+path, wrapper,
			fmt.Sprintf(`{%q:{%s}}`, wrapper, attributes))["id"].(string)
	}
	member := child(pool+"/members", "member", address)
	monitor := child("/healthmonitors", "healthmonitor", fmt.Sprintf(
		`"pool_id":%q,"type":"TCP","delay":1,"timeout":1,"max_retries":1`, strings.TrimPrefix(pool, "/pools/")))
	policy := child("/l7policies", "l7policy",
		fmt.Sprintf(`"listener_id":%q,"action":"REJECT"`, strings.TrimPrefix(listener, "/listeners/")))
	rule := child(policy+"/rules", "rule", `"type":"PATH","compare_type":"EQUAL_TO","value":"/a"`)
	kept := []any{"blue"}
	tags := func(t *testing.T, path, wrapper string) any {
		return caller.show(t, loadBalancerPath+path, wrapper)["tags"]
	}
	update := func(t *testing.T, path, wrapper, value string) {
		status, answer := caller.send(t, http.MethodPut, loadBalancerPath+path,
			fmt.Sprintf(`{%q:{"admin_state_up":true,"tags":%s}}`, wrapper, value))
		require.Equal(t, http.StatusOK, status, "%v", answer)
	}
	for _, test := range []struct {
		path, wrapper string
		after         any
	}{
		{"/loadbalancers/" + balancer, "loadbalancer", kept},
		{listener, "listener", kept},
		{pool, "pool", kept},
		{member, "member", kept},
		{monitor, "healthmonitor", kept},
		{policy, "l7policy", []any{}},
		{rule, "rule", []any{}},
	} {
		t.Run(test.wrapper, func(t *testing.T) {
			update(t, test.path, test.wrapper, `["blue"]`)
			update(t, test.path, test.wrapper, `null`)

			assert.Equal(t, test.after, tags(t, test.path, test.wrapper))
		})
	}

	batch, _ := caller.send(t, http.MethodPut, loadBalancerPath+pool+"/members",
		`{"members":[{`+address+`,"tags":null}]}`)

	assert.Equal(t, http.StatusAccepted, batch)
	assert.Equal(t, kept, tags(t, member, "member"))
}

// The database refuses a null in these columns.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/models.py#L329-L332
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/models.py#L373
func TestLoadBalancerRefusesNullPoolColumns(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	pool := loadBalancerPath + "/pools/" + caller.pool(t, balancer)
	for name, test := range map[string]struct{ method, path, attributes string }{
		"algorithm": {http.MethodPut, pool, `"lb_algorithm":null`},
		"TLS":       {http.MethodPut, pool, `"tls_enabled":null,"name":"changed"`},
		"persistence": {http.MethodPost, loadBalancerPath + "/pools", `"loadbalancer_id":"` + balancer + `","protocol":"HTTP",` +
			`"lb_algorithm":"ROUND_ROBIN","session_persistence":{"type":null}`},
	} {
		t.Run(name, func(t *testing.T) {
			status, _ := caller.send(t, test.method, test.path, `{"pool":{`+test.attributes+`}}`)
			current := caller.show(t, pool, "pool")
			parent := caller.show(t, loadBalancerPath+"/loadbalancers/"+balancer, "loadbalancer")

			assert.Equal(t, http.StatusInternalServerError, status)
			assert.Equal(t, "ROUND_ROBIN", current["lb_algorithm"])
			assert.Equal(t, false, current["tls_enabled"])
			assert.Empty(t, current["name"])
			assert.Equal(t, "ACTIVE", current["provisioning_status"])
			assert.Len(t, parent["pools"], 1)
		})
	}
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/health_monitor.py#L294-L315
func TestLoadBalancerLooksAtTheMonitorBeforeItsNulls(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	monitor := caller.create(t, loadBalancerPath+"/healthmonitors", "healthmonitor", fmt.Sprintf(
		`{"healthmonitor":{"pool_id":%q,"type":"TCP","delay":1,"timeout":1,"max_retries":1}}`,
		caller.pool(t, balancer)))["id"].(string)
	for name, test := range map[string]struct {
		id, attributes string
		status         int
		fault          string
	}{
		"missing monitor": {absentID, `"delay":null`, http.StatusNotFound, "Health Monitor " + absentID + " not found."},
		"HTTP option": {
			monitor, `"delay":null,"http_method":null`, http.StatusBadRequest,
			"http_method is not a valid option for health monitors of type TCP",
		},
		"nulls in order": {
			monitor, `"timeout":null,"max_retries":null`, http.StatusBadRequest,
			"None is not a valid option for max_retries",
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, answer := caller.send(t, http.MethodPut, loadBalancerPath+"/healthmonitors/"+test.id,
				`{"healthmonitor":{`+test.attributes+`}}`)

			assert.Equal(t, test.status, status)
			assert.Equal(t, test.fault, answer["faultstring"])
		})
	}
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/listener.py#L641-L651
func TestLoadBalancerChecksAListenerUpdateBeforeItsDefaultPool(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	listener := caller.listener(t, caller.balancer(t, caller.subnet(t), "web")["id"].(string), 80)

	status, answer := caller.send(t, http.MethodPut, loadBalancerPath+"/listeners/"+listener,
		fmt.Sprintf(`{"listener":{"default_pool_id":%q,"client_authentication":null}}`, absentID))

	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, nullClientAuthentication, answer["faultstring"])
}

// Octavia looks for the client CA under a key that the request never has, so it
// takes only server certificates for a reason to refuse the protocol.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/listener.py#L137-L140
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/types/listener.py#L25-L30
func TestLoadBalancerTakesAClientCAOnAPlainListener(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	path := loadBalancerPath + "/listeners/" + caller.listener(t, balancer, 80)
	authority := fmt.Sprintf(`"client_ca_tls_container_ref":%q`, absentID)
	certificate := fmt.Sprintf(`"default_tls_container_ref":%q`, absentID)
	create := func(attributes string) (int, map[string]any) {
		return caller.send(t, http.MethodPost, loadBalancerPath+"/listeners", fmt.Sprintf(
			`{"listener":{"loadbalancer_id":%q,"protocol":"HTTP","protocol_port":81,%s}}`, balancer, attributes))
	}

	updated, answer := caller.send(t, http.MethodPut, path, `{"listener":{`+authority+`}}`)
	stored := caller.show(t, path, "listener")
	alone, aloneFault := create(authority)
	both, bothFault := create(authority + "," + certificate)
	server, serverFault := caller.send(t, http.MethodPut, path, `{"listener":{`+certificate+`}}`)

	const notAllowed = "Validation failure: Certificate container references are not allowed on HTTP protocol listeners."
	assert.Equal(t, http.StatusOK, updated, "%v", answer)
	assert.Equal(t, absentID, stored["client_ca_tls_container_ref"])
	assert.Equal(t, http.StatusBadRequest, alone)
	assert.Equal(t, "Validation failure: An SNI or default certificate container reference must "+
		"be provided with a client CA container reference.", aloneFault["faultstring"])
	assert.Equal(t, http.StatusBadRequest, both)
	assert.Equal(t, notAllowed, bothFault["faultstring"])
	assert.Equal(t, http.StatusBadRequest, server)
	assert.Equal(t, notAllowed, serverFault["faultstring"])
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/tests/functional/api/v2/test_listener.py#L1899-L1990
func TestLoadBalancerClearsEveryListenerSettingTogether(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	path := loadBalancerPath + "/listeners/" + caller.create(t, loadBalancerPath+"/listeners", "listener", fmt.Sprintf(
		`{"listener":{"loadbalancer_id":%q,"protocol":"TERMINATED_HTTPS","protocol_port":443,"connection_limit":10,`+
			`"default_tls_container_ref":%q,"client_ca_tls_container_ref":%q,"client_crl_container_ref":%q,`+
			`"client_authentication":"OPTIONAL","insert_headers":{"X-Forwarded-For":"true"},`+
			`"tls_versions":["TLSv1.3"],"alpn_protocols":["http/1.0"],"hsts_max_age":20,`+
			`"hsts_include_subdomains":true,"hsts_preload":true}}`,
		balancer, absentID, absentID, absentID))["id"].(string)

	status, answer := caller.send(t, http.MethodPut, path, `{"listener":{"connection_limit":null,`+
		`"default_tls_container_ref":null,"sni_container_refs":null,"insert_headers":null,`+
		`"client_ca_tls_container_ref":null,"client_crl_container_ref":null,"client_authentication":null,`+
		`"tls_versions":null,"tls_ciphers":null,"alpn_protocols":null,"hsts_max_age":null,`+
		`"hsts_include_subdomains":null,"hsts_preload":null}}`)
	cleared := caller.show(t, path, "listener")

	require.Equal(t, http.StatusOK, status, "%v", answer)
	for name, value := range map[string]any{
		"connection_limit": -1.0, "default_tls_container_ref": nil, "sni_container_refs": []any{},
		"insert_headers": map[string]any{}, "client_ca_tls_container_ref": nil, "client_crl_container_ref": nil,
		"client_authentication": "NONE", "tls_versions": []any{"TLSv1.2", "TLSv1.3"},
		"alpn_protocols": []any{"h2", "http/1.1", "http/1.0"}, "hsts_max_age": nil,
		"hsts_include_subdomains": false, "hsts_preload": false,
	} {
		assert.Equal(t, value, cleared[name], name)
	}
}
