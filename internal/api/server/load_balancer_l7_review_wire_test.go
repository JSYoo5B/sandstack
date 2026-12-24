package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/network/drivers/neutron/allowed_address_pairs.py#L496-L509
func TestLoadBalancerDeletionKeepsAPortThatBecameASubport(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "web")
	balancerPath := loadBalancerPath + "/loadbalancers/" + balancer["id"].(string)
	vipPort := balancer["vip_port_id"].(string)
	portPath := "/network/v2.0/ports/" + vipPort
	parent := caller.create(t, "/network/v2.0/ports", "port", fmt.Sprintf(
		`{"port":{"network_id":%q}}`, caller.show(t, portPath, "port")["network_id"]))
	// Networking takes no port with a device as a subport.
	admin := loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID}
	detached, answer := admin.send(t, http.MethodPut, portPath, `{"port":{"device_id":""}}`)
	require.Equal(t, http.StatusOK, detached, "%v", answer)
	caller.create(t, "/network/v2.0/trunks", "trunk", fmt.Sprintf(
		`{"trunk":{"port_id":%q,"sub_ports":[{"port_id":%q,"segmentation_type":"vlan","segmentation_id":7}]}}`,
		parent["id"], vipPort))

	deleted, _ := caller.send(t, http.MethodDelete, balancerPath, "")
	gone, _ := caller.send(t, http.MethodGet, balancerPath, "")
	kept := caller.show(t, portPath, "port")

	assert.Equal(t, http.StatusNoContent, deleted)
	assert.Equal(t, http.StatusNotFound, gone)
	assert.Equal(t, "trunk:subport", kept["device_owner"])
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/listener.py#L193-L345
func TestListenerCreationFailsOnInlineChildrenOnceItIsValid(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	for name, test := range map[string]struct {
		attributes string
		status     int
	}{
		"pool":     {`"protocol":"HTTP","default_pool":{"name":"web","protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}`, 500},
		"policies": {`"protocol":"HTTP","l7policies":[{"action":"REJECT"}]`, 500},
		"invalid":  {`"protocol":"TERMINATED_HTTPS","l7policies":[{"action":"REJECT"}]`, 400},
	} {
		t.Run(name, func(t *testing.T) {
			status, answer := caller.send(t, http.MethodPost, loadBalancerPath+"/listeners", fmt.Sprintf(
				`{"listener":{"loadbalancer_id":%q,"protocol_port":80,%s}}`, balancer, test.attributes))
			_, left := caller.send(t, http.MethodGet, loadBalancerPath+"/listeners", "")

			assert.Equal(t, test.status, status, "%v", answer)
			assert.Empty(t, left["listeners"])
			assert.Equal(t, "ACTIVE", caller.status(t, "loadbalancers", "loadbalancer", balancer))
		})
	}
}

// Octavia needs Python 3.11, whose expressions have possessive quantifiers.
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/pyproject.toml#L14
func TestL7RuleTakesPossessiveQuantifiers(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	listener := caller.listener(t, caller.balancer(t, caller.subnet(t), "web")["id"].(string), 80)
	policy := caller.l7Policy(t, listener, `"action":"REJECT"`)["id"].(string)
	for pattern, expected := range map[string]int{
		"^/a++b": 201, "^/a*+b": 201, "^/a?+b": 201, "^/a{2}+b": 201,
		"^/a**": 400, "^/a+?+": 400,
	} {
		status, answer := caller.send(t, http.MethodPost, l7PoliciesPath+"/"+policy+"/rules", fmt.Sprintf(
			`{"rule":{"type":"PATH","compare_type":"REGEX","value":%q}}`, pattern))

		assert.Equal(t, expected, status, "%s: %v", pattern, answer)
	}
}

// Rules, policies, and pools stay within their project and load balancer.
func TestL7ResourcesStayInTheirProjectAndLoadBalancer(t *testing.T) {
	instance := startLoadBalancerServer(t)
	createControlFixture(t, instance, secondFixtureBody)
	owner := newLoadBalancerCaller(t, instance)
	token, _ := issueToken(t, instance, passwordRequest(secondUsername, secondPassword, secondProjectName))
	stranger := loadBalancerCaller{instance: instance, token: token}
	subnet := owner.subnet(t)
	first := owner.listener(t, owner.balancer(t, subnet, "first")["id"].(string), 80)
	second := owner.balancer(t, subnet, "second")["id"].(string)
	pool := owner.create(t, loadBalancerPath+"/pools", "pool", fmt.Sprintf(
		`{"pool":{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}}`, second))["id"].(string)
	policy := owner.l7Policy(t, first, `"action":"REJECT"`)["id"].(string)
	other := owner.l7Policy(t, first, `"action":"REJECT"`)["id"].(string)
	ruleBody := `{"rule":{"type":"PATH","compare_type":"STARTS_WITH","value":"/a"}}`
	rule := owner.create(t, l7PoliciesPath+"/"+policy+"/rules", "rule", ruleBody)["id"].(string)
	toPool := fmt.Sprintf(`{"l7policy":{"action":"REDIRECT_TO_POOL","redirect_pool_id":%q}}`, pool)

	for name, test := range map[string]struct {
		caller             loadBalancerCaller
		method, path, body string
		status             int
	}{
		"stranger reads":         {stranger, http.MethodGet, "/" + policy, "", 403},
		"stranger changes":       {stranger, http.MethodPut, "/" + policy, toPool, 403},
		"stranger deletes":       {stranger, http.MethodDelete, "/" + policy, "", 403},
		"stranger lists rules":   {stranger, http.MethodGet, "/" + policy + "/rules", "", 403},
		"stranger adds a rule":   {stranger, http.MethodPost, "/" + policy + "/rules", ruleBody, 403},
		"stranger deletes rule":  {stranger, http.MethodDelete, "/" + policy + "/rules/" + rule, "", 403},
		"rule of another policy": {owner, http.MethodDelete, "/" + other + "/rules/" + rule, "", 404},
		"pool elsewhere":         {owner, http.MethodPut, "/" + policy, toPool, 404},
	} {
		t.Run(name, func(t *testing.T) {
			status, answer := test.caller.send(t, test.method, l7PoliciesPath+test.path, test.body)

			assert.Equal(t, test.status, status, "%v", answer)
		})
	}
	_, listed := stranger.send(t, http.MethodGet, l7PoliciesPath, "")
	assert.Empty(t, listed["l7policies"])
	assert.Equal(t, "REJECT", owner.show(t, l7PoliciesPath+"/"+policy, "l7policy")["action"])
}
