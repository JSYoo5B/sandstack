package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const absentID = "11111111-2222-4333-8444-555555555555"

// The database of Octavia refuses a null that WSME lets through for a required
// attribute. Health monitors check for it themselves.
func TestLoadBalancerRefusesNullRequiredAttributes(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	subnetID := caller.subnet(t)
	balancer := caller.balancer(t, subnetID, "web")["id"].(string)
	pool := caller.create(t, loadBalancerPath+"/pools", "pool", fmt.Sprintf(
		`{"pool":{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}}`, balancer))["id"].(string)
	members := "/pools/" + pool + "/members"
	listener := `{"listener":{"loadbalancer_id":"` + balancer + `",%s}}`
	newPool := `{"pool":{"loadbalancer_id":"` + balancer + `",%s}}`
	monitor := `{"healthmonitor":{"pool_id":"` + pool + `",%s}}`
	const unknown, address = "Something unknown went wrong", "None does not appear to be an IPv4 or IPv6 address"
	for name, test := range map[string]struct {
		method, path, wrapper, attributes string
		status                            int
		fault                             string
	}{
		"listener protocol": {
			http.MethodPost, "/listeners", listener, `"protocol":null,"protocol_port":80`,
			http.StatusBadRequest, "None is not a valid option for protocol",
		},
		"listener port": {
			http.MethodPost, "/listeners", listener, `"protocol":"HTTP","protocol_port":null`,
			http.StatusBadRequest, "HTTP is not a valid option for protocol",
		},
		"pool protocol": {
			http.MethodPost, "/pools", newPool, `"protocol":null,"lb_algorithm":"ROUND_ROBIN"`,
			http.StatusInternalServerError, unknown,
		},
		"pool algorithm": {
			http.MethodPost, "/pools", newPool, `"protocol":"HTTP","lb_algorithm":null`,
			http.StatusInternalServerError, unknown,
		},
		"member address": {
			http.MethodPost, members, `{"member":{%s}}`, `"address":null,"protocol_port":80`,
			http.StatusInternalServerError, address,
		},
		"member port": {
			http.MethodPost, members, `{"member":{%s}}`, `"address":"10.0.0.9","protocol_port":null`,
			http.StatusInternalServerError, unknown,
		},
		"member port in a batch": {
			http.MethodPut, members, `{"members":[{%s}]}`, `"address":"10.0.0.9","protocol_port":null`,
			http.StatusInternalServerError, unknown,
		},
		"monitor type": {
			http.MethodPost, "/healthmonitors", monitor, `"type":null,"delay":1,"timeout":1,"max_retries":1`,
			http.StatusBadRequest, "None is not a valid option for type",
		},
		"monitor delay": {
			http.MethodPost, "/healthmonitors", monitor, `"type":"TCP","delay":null,"timeout":1,"max_retries":1`,
			http.StatusBadRequest, "None is not a valid option for delay",
		},
		"monitor timeout": {
			http.MethodPost, "/healthmonitors", monitor, `"type":"TCP","delay":1,"timeout":null,"max_retries":1`,
			http.StatusBadRequest, "None is not a valid option for timeout",
		},
		"monitor retries": {
			http.MethodPost, "/healthmonitors", monitor, `"type":"TCP","delay":1,"timeout":1,"max_retries":null`,
			http.StatusBadRequest, "None is not a valid option for max_retries",
		},
		"monitor retries down": {
			http.MethodPost, "/healthmonitors", monitor,
			`"type":"TCP","delay":1,"timeout":1,"max_retries":1,"max_retries_down":null`,
			http.StatusInternalServerError, unknown,
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, answer := caller.send(t, test.method, loadBalancerPath+test.path,
				fmt.Sprintf(test.wrapper, test.attributes))
			current := caller.show(t, loadBalancerPath+"/loadbalancers/"+balancer, "loadbalancer")

			assert.Equal(t, test.status, status)
			assert.Equal(t, test.fault, answer["faultstring"])
			assert.Equal(t, "ACTIVE", current["provisioning_status"])
			assert.Empty(t, current["listeners"])
			assert.Len(t, current["pools"], 1)
		})
	}
}

func TestLoadBalancerLooksUpTheResourceBeforeAnEmptyWrapper(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	pool := caller.create(t, loadBalancerPath+"/pools", "pool", fmt.Sprintf(
		`{"pool":{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}}`, balancer))["id"].(string)
	for path, resource := range map[string]string{
		"/loadbalancers/": "Load Balancer", "/listeners/": "Listener", "/pools/": "Pool",
		"/pools/" + pool + "/members/": "Member", "/healthmonitors/": "Health Monitor", "/l7policies/": "L7 Policy",
	} {
		t.Run(resource, func(t *testing.T) {
			status, answer := caller.send(t, http.MethodPut, loadBalancerPath+path+absentID, `{}`)

			assert.Equal(t, http.StatusNotFound, status)
			assert.Equal(t, resource+" "+absentID+" not found.", answer["faultstring"])
		})
	}
}

func TestLoadBalancerReadsTheBodyBeforeItMissesTheID(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	for name, test := range map[string]struct{ path, body, fault string }{
		"unknown protocol": {
			"/listeners", `{"listener":{"alpn_protocols":["bad"]}}`,
			"Invalid input for field/attribute alpn_protocols. Value: '['bad']'. " +
				"Value should be a valid ALPN protocol ID",
		},
		"unknown attribute": {
			"/quotas", `{"quota":{"color":1}}`, "Unknown attribute for argument quotas.quota: color",
		},
		"valid body": {"/pools", `{"pool":{"name":"web"}}`, `Missing argument: "id"`},
		"no wrapper": {"/pools", `{}`, `Missing argument: "id"`},
		"no body":    {"/quotas", ``, `Missing argument: "project_id"`},
	} {
		t.Run(name, func(t *testing.T) {
			status, answer := caller.send(t, http.MethodPut, loadBalancerPath+test.path, test.body)

			assert.Equal(t, http.StatusBadRequest, status)
			assert.Equal(t, test.fault, answer["faultstring"])
		})
	}
}

// Octavia keeps the references in a table whose key ends with them.
func TestLoadBalancerListsSNIContainersInOrder(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)

	created := caller.create(t, loadBalancerPath+"/listeners", "listener", fmt.Sprintf(
		`{"listener":{"loadbalancer_id":%q,"protocol":"TERMINATED_HTTPS","protocol_port":443,`+
			`"sni_container_refs":["b","c","a"]}}`, balancer))

	assert.Equal(t, []any{"a", "b", "c"}, created["sni_container_refs"])
}

func TestLoadBalancerRefusesUnknownMemberSubnets(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	subnetID := caller.subnet(t)
	balancer := caller.balancer(t, subnetID, "web")["id"].(string)
	pool := caller.create(t, loadBalancerPath+"/pools", "pool", fmt.Sprintf(
		`{"pool":{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}}`, balancer))["id"].(string)
	const member = `{"address":"10.0.0.9","protocol_port":80,"subnet_id":"` + absentID + `"}`
	for name, test := range map[string]struct{ method, path, body string }{
		"create": {http.MethodPost, "/pools/" + pool + "/members", `{"member":` + member + `}`},
		"batch":  {http.MethodPut, "/pools/" + pool + "/members", `{"members":[` + member + `]}`},
		"tree": {http.MethodPost, "/loadbalancers", `{"loadbalancer":{"vip_subnet_id":"` + subnetID +
			`","pools":[{"name":"web","protocol":"HTTP","lb_algorithm":"ROUND_ROBIN","members":[` + member + `]}]}}`},
	} {
		t.Run(name, func(t *testing.T) {
			status, answer := caller.send(t, test.method, loadBalancerPath+test.path, test.body)

			assert.Equal(t, http.StatusBadRequest, status)
			assert.Equal(t, "Subnet "+absentID+" not found.", answer["faultstring"])
		})
	}
}

func TestLoadBalancerShowsNoAddressWhereTheGivenPortHasNone(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	first := caller.subnet(t)
	networkID := caller.show(t, "/network/v2.0/subnets/"+first, "subnet")["network_id"]
	second := caller.create(t, "/network/v2.0/subnets", "subnet", fmt.Sprintf(
		`{"subnet":{"network_id":%q,"ip_version":4,"cidr":"10.77.0.0/24"}}`, networkID))["id"].(string)
	port := caller.create(t, "/network/v2.0/ports", "port", fmt.Sprintf(
		`{"port":{"network_id":%q,"fixed_ips":[{"subnet_id":%q}]}}`, networkID, first))["id"].(string)

	created := caller.create(t, loadBalancerPath+"/loadbalancers", "loadbalancer", fmt.Sprintf(
		`{"loadbalancer":{"vip_port_id":%q,"vip_subnet_id":%q,"additional_vips":[{"subnet_id":%q}]}}`,
		port, first, second))

	require.Len(t, created["additional_vips"], 1)
	additional := created["additional_vips"].([]any)[0].(map[string]any)
	assert.Equal(t, second, additional["subnet_id"])
	assert.Nil(t, additional["ip_address"])
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/tests/functional/api/test_content_types.py#L128-L152
func TestLoadBalancerRefusesOtherFormatsAsPecanDoes(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))

	for _, path := range []string{"/load-balancer/", loadBalancerPath + "/loadbalancers"} {
		status, _, body := request(t, caller.instance, http.MethodGet, path, "", map[string]string{
			"X-Auth-Token": caller.token, "Accept": "application/xml,text/html",
		})

		assert.Equal(t, http.StatusNotAcceptable, status, path)
		assert.JSONEq(t, `{"code":406,"title":"Not Acceptable",
			"description":"Only content type application/json is accepted."}`, string(body), path)
	}
}
