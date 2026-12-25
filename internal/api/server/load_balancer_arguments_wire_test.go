package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (c loadBalancerCaller) pool(t *testing.T, balancerID string) string {
	t.Helper()
	return c.create(t, loadBalancerPath+"/pools", "pool", fmt.Sprintf(
		`{"pool":{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}}`, balancerID))["id"].(string)
}

// https://opendev.org/x/wsme/src/commit/112aa3033dc41bd53e4dac14187ecb12c318a964/wsme/rest/args.py
func TestLoadBalancerRefusesUnknownQueryArguments(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	balancer := caller.balancer(t, caller.subnet(t), "web")
	balancerID := balancer["id"].(string)
	listener := caller.listener(t, balancerID, 80)
	pool := caller.pool(t, balancerID)
	for name, test := range map[string]struct{ method, path, body, unknown string }{
		"create before its body":   {http.MethodPost, "/loadbalancers?verbose=1", `{`, "verbose"},
		"ID on a create":           {http.MethodPost, "/pools?id=1", `{}`, "id"},
		"update":                   {http.MethodPut, "/pools/" + pool + "?id=1&b=1&a=1&b=2", `{}`, "a, b"},
		"member batch":             {http.MethodPut, "/pools/" + pool + "/members?additive_only=true&id=1", `{}`, "id"},
		"delete":                   {http.MethodDelete, "/pools/" + pool + "?cascade=true", "", "cascade"},
		"misspelled cascade":       {http.MethodDelete, "/loadbalancers/" + balancerID + "?cascad=true", "", "cascad"},
		"unknown resource":         {http.MethodDelete, "/listeners/" + absentID + "?force=1", "", "force"},
		"ID argument of a flavor":  {http.MethodDelete, "/flavors/" + absentID + "?id=1", "", "id"},
		"collection without an ID": {http.MethodDelete, "/pools?force=1", "", "force"},
		"failover":                 {http.MethodPut, "/loadbalancers/" + balancerID + "/failover?id=1", "", "id"},
		"status tree":              {http.MethodGet, "/loadbalancers/" + balancerID + "/status?fields=id", "", "fields"},
		"listener counters":        {http.MethodGet, "/listeners/" + listener + "/stats?verbose=1", "", "verbose"},
	} {
		t.Run(name, func(t *testing.T) {
			status, answer := caller.send(t, test.method, loadBalancerPath+test.path, test.body)

			assert.Equal(t, http.StatusBadRequest, status)
			assert.Equal(t, `Unknown argument: "`+test.unknown+`"`, answer["faultstring"])
		})
	}

	kept := caller.show(t, loadBalancerPath+"/pools/"+pool+"?verbose=1", "pool")

	assert.Equal(t, pool, kept["id"])
}

func TestLoadBalancerFailsOnABodyWithoutItsResource(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller, admin := newLoadBalancerCaller(t, instance), loadBalancerAdmin(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	listener, pool := caller.listener(t, balancer, 80), caller.pool(t, balancer)
	policy := caller.l7Policy(t, listener, `"action":"REJECT"`)["id"].(string)
	monitor := caller.create(t, loadBalancerPath+"/healthmonitors", "healthmonitor", fmt.Sprintf(
		`{"healthmonitor":{"pool_id":%q,"type":"TCP","delay":1,"timeout":1,"max_retries":1}}`, pool))["id"].(string)
	const unset, null = "'UnsetType' object has no attribute ", "'NoneType' object has no attribute "
	for name, test := range map[string]struct {
		caller             loadBalancerCaller
		method, path, body string
		status             int
		fault              string
	}{
		"load balancer": {caller, http.MethodPost, "/loadbalancers", `{}`, 500, unset + "'project_id'"},
		"null":          {caller, http.MethodPost, "/pools", `{"pool":null}`, 500, null + "'listener_id'"},
		"member":        {caller, http.MethodPost, "/pools/" + pool + "/members", `{}`, 500, unset + "'address'"},
		"rule": {
			caller, http.MethodPost, "/l7policies/" + policy + "/rules", `{}`, 400,
			"Error parsing L7Rule: " + unset + "'value'",
		},
		"flavor without the role": {
			caller, http.MethodPost, "/flavors", `{}`, 403, "Policy does not allow this request to be performed.",
		},
		"flavor": {admin, http.MethodPost, "/flavors", `{}`, 500, unset + "'to_dict'"},
		"updated load balancer": {
			caller, http.MethodPut, "/loadbalancers/" + balancer, `{}`, 500, unset + "'vip_sg_ids'",
		},
		"updated listener": {
			caller, http.MethodPut, "/listeners/" + listener, `{}`, 400,
			"Validation failure: No listener object supplied.",
		},
		"updated pool":    {caller, http.MethodPut, "/pools/" + pool, `{}`, 500, unset + "'tls_versions'"},
		"updated monitor": {caller, http.MethodPut, "/healthmonitors/" + monitor, `{}`, 500, unset + "'http_method'"},
		"updated policy":  {caller, http.MethodPut, "/l7policies/" + policy, `{}`, 500, unset + "'to_dict'"},
		"member batch": {
			caller, http.MethodPut, "/pools/" + pool + "/members", `{}`, 500, "'UnsetType' object is not iterable",
		},
		"quota": {admin, http.MethodPut, "/quotas/" + absentID, `{}`, 500, "'quota'"},
	} {
		t.Run(name, func(t *testing.T) {
			status, answer := test.caller.send(t, test.method, loadBalancerPath+test.path, test.body)

			assert.Equal(t, test.status, status)
			assert.Equal(t, test.fault, answer["faultstring"])
		})
	}
}

// Pecan passes a further path segment to the controller as an argument.
// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L337-L393
func TestLoadBalancerTakesAFurtherSegmentForAnArgument(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	subnet := caller.subnet(t)
	balancer := caller.balancer(t, subnet, "web")["id"].(string)
	pool := caller.pool(t, balancer)
	path := loadBalancerPath + "/loadbalancers/" + balancer

	shown := caller.show(t, path+"/other", "loadbalancer")
	updated, refusal := caller.send(t, http.MethodPut, loadBalancerPath+"/pools/"+pool+"/other", `{}`)
	poolDeleted, _ := caller.send(t, http.MethodDelete, loadBalancerPath+"/pools/"+pool+"/other", "")
	statusDeleted, _ := caller.send(t, http.MethodDelete, path+"/status", "")
	failoverDeleted, missing := caller.send(t, http.MethodDelete, path+"/failover", "")
	listed, balancers := caller.send(t, http.MethodGet, path+"/failover", "")
	parentDeleted, _ := caller.send(t, http.MethodDelete, path+"/other", "")
	overridden, _ := caller.send(t, http.MethodDelete, path+"/true?cascade=false", "")
	caller.show(t, path, "loadbalancer")
	cascaded, _ := caller.send(t, http.MethodDelete, path+"/true", "")
	gone, _ := caller.send(t, http.MethodGet, path, "")

	assert.Empty(t, shown)
	assert.Equal(t, http.StatusBadRequest, updated)
	assert.Equal(t, "Invalid input for field/attribute pool_. Value: 'other'. unable to convert to PoolRootPut. "+
		"Error: Base.__init__() takes 1 positional argument but 2 were given", refusal["faultstring"])
	assert.Equal(t, http.StatusNotFound, poolDeleted)
	assert.Equal(t, http.StatusMethodNotAllowed, statusDeleted)
	assert.Equal(t, http.StatusBadRequest, failoverDeleted)
	assert.Equal(t, `Missing argument: "id"`, missing["faultstring"])
	assert.Equal(t, http.StatusOK, listed)
	assert.Len(t, balancers["loadbalancers"], 1)
	assert.Equal(t, http.StatusBadRequest, parentDeleted)
	assert.Equal(t, http.StatusBadRequest, overridden)
	assert.Equal(t, http.StatusNoContent, cascaded)
	assert.Equal(t, http.StatusNotFound, gone)
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/repositories.py#L587-L630
func TestLoadBalancerCountsOnlySingleL7RequestsTowardsQuotas(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller, admin := newLoadBalancerCaller(t, instance), loadBalancerAdmin(t, instance)
	subnet := caller.subnet(t)
	balancer := caller.balancer(t, subnet, "web")
	listener := caller.listener(t, balancer["id"].(string), 80)
	limited, answer := admin.send(t, http.MethodPut, loadBalancerPath+"/quotas/"+balancer["project_id"].(string),
		`{"quota":{"l7policy":2,"l7rule":1}}`)
	require.Equal(t, http.StatusAccepted, limited, "%v", answer)
	create := func(path, body string) int {
		status, _ := caller.send(t, http.MethodPost, loadBalancerPath+path, body)
		return status
	}
	policy := fmt.Sprintf(`{"l7policy":{"listener_id":%q,"action":"REJECT"}}`, listener)
	const rule = `{"rule":{"type":"PATH","compare_type":"STARTS_WITH","value":"/old"}}`

	first := caller.l7Policy(t, listener, `"action":"REJECT"`)["id"].(string)
	tree := create("/loadbalancers", fmt.Sprintf(`{"loadbalancer":{"vip_subnet_id":%q,"listeners":[{"protocol":"HTTP",`+
		`"protocol_port":80,"l7policies":[{"action":"REJECT"}]}]}}`, subnet))
	second, third := create("/l7policies", policy), create("/l7policies", policy)
	firstRule := create("/l7policies/"+first+"/rules", rule)
	deleted, _ := caller.send(t, http.MethodDelete, l7PoliciesPath+"/"+first, "")
	replacement := caller.l7Policy(t, listener, `"action":"REJECT"`)["id"].(string)
	ruleAfterItsPolicy := create("/l7policies/"+replacement+"/rules", rule)

	assert.Equal(t, http.StatusCreated, tree)
	assert.Equal(t, http.StatusCreated, second)
	assert.Equal(t, http.StatusForbidden, third)
	assert.Equal(t, http.StatusCreated, firstRule)
	assert.Equal(t, http.StatusNoContent, deleted)
	assert.Equal(t, http.StatusForbidden, ruleAfterItsPolicy)
}

// Octavia overwrites a port_id in additional_vips with the VIP's own port.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/db/repositories.py#L328-L333
func TestLoadBalancerLeavesThePortOfAnAdditionalVIPAlone(t *testing.T) {
	caller := newLoadBalancerCaller(t, startLoadBalancerServer(t))
	first := caller.subnet(t)
	network := caller.show(t, "/network/v2.0/subnets/"+first, "subnet")["network_id"]
	second := caller.create(t, "/network/v2.0/subnets", "subnet", fmt.Sprintf(
		`{"subnet":{"network_id":%q,"ip_version":4,"cidr":"10.78.0.0/24"}}`, network))["id"].(string)
	port := caller.create(t, "/network/v2.0/ports", "port", fmt.Sprintf(`{"port":{"network_id":%q}}`, network))
	portPath := "/network/v2.0/ports/" + port["id"].(string)

	created := caller.create(t, loadBalancerPath+"/loadbalancers", "loadbalancer", fmt.Sprintf(
		`{"loadbalancer":{"vip_subnet_id":%q,"additional_vips":[{"subnet_id":%q,"port_id":%q}]}}`,
		first, second, port["id"]))
	vip := caller.show(t, "/network/v2.0/ports/"+created["vip_port_id"].(string), "port")
	during := caller.show(t, portPath, "port")
	deleted, _ := caller.send(t, http.MethodDelete, loadBalancerPath+"/loadbalancers/"+created["id"].(string), "")
	after := caller.show(t, portPath, "port")

	assert.Len(t, vip["fixed_ips"], 2)
	assert.Equal(t, port, during)
	assert.Equal(t, http.StatusNoContent, deleted)
	assert.Equal(t, port, after)
}
