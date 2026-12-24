package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const l7PoliciesPath = loadBalancerPath + "/l7policies"

func (c loadBalancerCaller) l7Policy(t *testing.T, listenerID, attributes string) map[string]any {
	t.Helper()
	return c.create(t, l7PoliciesPath, "l7policy", fmt.Sprintf(
		`{"l7policy":{"listener_id":%q,%s}}`, listenerID, attributes))
}

func TestL7PolicyAndRuleBodies(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	listener := caller.listener(t, caller.balancer(t, caller.subnet(t), "web")["id"].(string), 80)

	policy := caller.l7Policy(t, listener, `"name":"moved","action":"REDIRECT_TO_URL","redirect_url":"https://example.com/"`)
	policyPath := l7PoliciesPath + "/" + policy["id"].(string)
	rule := caller.create(t, policyPath+"/rules", "rule",
		`{"rule":{"type":"PATH","compare_type":"STARTS_WITH","value":"/old"}}`)
	read := caller.show(t, policyPath, "l7policy")
	changed, answer := caller.send(t, http.MethodPut, policyPath+"/rules/"+rule["id"].(string),
		`{"rule":{"invert":true}}`)
	shown := caller.show(t, loadBalancerPath+"/listeners/"+listener, "listener")

	assert.Equal(t, map[string]any{
		"id": policy["id"], "name": "moved", "description": "", "listener_id": listener,
		"action": "REDIRECT_TO_URL", "redirect_url": "https://example.com/", "redirect_prefix": nil,
		"redirect_pool_id": nil, "redirect_http_code": 302.0, "position": 1.0, "rules": []any{},
		"admin_state_up": true, "tags": []any{}, "provisioning_status": "PENDING_CREATE",
		"operating_status": "OFFLINE", "project_id": policy["project_id"], "tenant_id": policy["project_id"],
		"created_at": policy["created_at"], "updated_at": nil,
	}, policy)
	assert.Equal(t, map[string]any{
		"id": rule["id"], "type": "PATH", "compare_type": "STARTS_WITH", "key": nil, "value": "/old",
		"invert": false, "admin_state_up": true, "tags": []any{}, "provisioning_status": "PENDING_CREATE",
		"operating_status": "OFFLINE", "project_id": policy["project_id"], "tenant_id": policy["project_id"],
		"created_at": rule["created_at"], "updated_at": nil,
	}, rule)
	assert.Equal(t, "ACTIVE", read["provisioning_status"])
	assert.Equal(t, "ONLINE", read["operating_status"])
	assert.Equal(t, []any{map[string]any{"id": rule["id"]}}, read["rules"])
	assert.Equal(t, http.StatusOK, changed)
	assert.Equal(t, true, answer["rule"].(map[string]any)["invert"])
	assert.Equal(t, []any{map[string]any{"id": policy["id"]}}, shown["l7policies"])
}

func TestL7RequestRefusals(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	listener := caller.listener(t, caller.balancer(t, caller.subnet(t), "web")["id"].(string), 80)
	policy := caller.l7Policy(t, listener, `"action":"REJECT"`)["id"].(string)
	create := func(attributes string) string {
		return fmt.Sprintf(`{"l7policy":{"listener_id":%q,%s}}`, listener, attributes)
	}
	for name, test := range map[string]struct {
		method, path, body string
		status             int
		field, message     string
	}{
		"URL": {
			http.MethodPost, "", create(`"action":"REDIRECT_TO_URL","redirect_url":"ftp://example.com"`), 400, "faultstring",
			"Invalid input for field/attribute redirect_url. Value: 'ftp://example.com'. Value must be a valid URL string",
		},
		"redirect code": {
			http.MethodPost, "", create(`"action":"REJECT","redirect_http_code":200`), 400, "faultstring",
			"Invalid input for field/attribute redirect_http_code. Value: '200'. " +
				"Value should be one of: 301, 302, 303, 307, 308",
		},
		"position": {
			http.MethodPost, "", create(`"action":"REJECT","position":0`), 400, "faultstring",
			"Invalid input for field/attribute position. Value: '0'. Value should be greater or equal to 1",
		},
		"empty update": {
			http.MethodPut, "/" + policy, `{"l7policy":{}}`, 400, "faultstring",
			"Invalid L7 Policy arguments: Invalid update options",
		},
		"rule body": {
			http.MethodPost, "/" + policy + "/rules", "", 400, "faultstring", `Missing argument: "rule_"`,
		},
		"rule value": {
			http.MethodPost, "/" + policy + "/rules",
			`{"rule":{"type":"HOST_NAME","compare_type":"EQUAL_TO","value":"a b"}}`, 400, "faultstring",
			"Error parsing L7Rule: Invalid characters in comparison value",
		},
		"unknown policy": {http.MethodGet, "/none", "", 404, "faultstring", "L7 Policy none not found."},
		"unknown rule": {
			http.MethodGet, "/" + policy + "/rules/none", "", 404, "faultstring", "L7 Rule none not found.",
		},
		"rules of no policy": {
			http.MethodPost, "/none/rules", "", 404, "description", "L7Policy none not found.",
		},
		"unrouted rules of no policy": {
			http.MethodPatch, "/none/rules", "", 404, "description", "L7Policy none not found.",
		},
		"delete without ID": {http.MethodDelete, "", "", 400, "faultstring", `Missing argument: "id"`},
	} {
		t.Run(name, func(t *testing.T) {
			status, answer := caller.send(t, test.method, l7PoliciesPath+test.path, test.body)

			assert.Equal(t, test.status, status)
			assert.Equal(t, test.message, answer[test.field], "%v", answer)
		})
	}
	patched, headers, _ := request(t, instance, http.MethodPatch, l7PoliciesPath+"/"+policy+"/rules", "",
		map[string]string{"X-Auth-Token": caller.token})
	assert.Equal(t, http.StatusMethodNotAllowed, patched)
	assert.Equal(t, "DELETE, GET, POST, PUT", headers.Get("Allow"))
}

func TestL7PoliciesInAPopulatedLoadBalancer(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	subnet := caller.subnet(t)

	created := caller.create(t, loadBalancerPath+"/loadbalancers", "loadbalancer", fmt.Sprintf(
		`{"loadbalancer":{"vip_subnet_id":%q,"listeners":[{"protocol":"HTTP","protocol_port":80,
		"default_pool":{"name":"web"},"l7policies":[
			{"name":"images","action":"REDIRECT_TO_POOL",
			 "redirect_pool":{"name":"images","protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"},
			 "rules":[{"type":"PATH","compare_type":"STARTS_WITH","value":"/images"}]},
			{"name":"blocked","action":"REJECT","position":1}]}],
		"pools":[{"name":"web","protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}]}}`, subnet))
	balancerPath := loadBalancerPath + "/loadbalancers/" + created["id"].(string)
	_, status := caller.send(t, http.MethodGet, balancerPath+"/status", "")
	refused, fault := caller.send(t, http.MethodPost, loadBalancerPath+"/loadbalancers", fmt.Sprintf(
		`{"loadbalancer":{"vip_subnet_id":%q,"listeners":[{"protocol":"HTTP","protocol_port":80,"l7policies":[
			{"action":"REDIRECT_TO_POOL","redirect_pool":{"name":"missing"}}]}]}}`, subnet))

	policies := created["listeners"].([]any)[0].(map[string]any)["l7policies"].([]any)
	require.Len(t, policies, 2)
	assert.Equal(t, "blocked", policies[0].(map[string]any)["name"])
	images := policies[1].(map[string]any)
	assert.Equal(t, 2.0, images["position"])
	require.Len(t, images["rules"], 1)
	assert.Equal(t, "/images", images["rules"].([]any)[0].(map[string]any)["value"])
	tree := status["statuses"].(map[string]any)["loadbalancer"].(map[string]any)
	pools := tree["listeners"].([]any)[0].(map[string]any)["pools"].([]any)
	require.Len(t, pools, 2)
	assert.Equal(t, "web", pools[0].(map[string]any)["name"])
	assert.Equal(t, images["redirect_pool_id"], pools[1].(map[string]any)["id"])
	assert.Equal(t, "ONLINE", pools[1].(map[string]any)["operating_status"])
	assert.Equal(t, http.StatusBadRequest, refused)
	assert.Equal(t, "Validation failure: Pool 'missing' was referenced but no full definition was found.",
		fault["faultstring"])

	deleted, _ := caller.send(t, http.MethodDelete, balancerPath+"?cascade=true", "")
	_, left := caller.send(t, http.MethodGet, l7PoliciesPath, "")
	assert.Equal(t, http.StatusNoContent, deleted)
	assert.Empty(t, left["l7policies"])
}

func TestL7PoliciesCanBeHeldFailedAndReset(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	listener := caller.listener(t, balancer, 80)
	require.Equal(t, http.StatusNoContent, loadBalancerControl(t, instance, http.MethodPut, "/hold-operations"))
	policy := caller.l7Policy(t, listener, `"action":"REJECT"`)["id"].(string)

	refused, fault := caller.send(t, http.MethodDelete, l7PoliciesPath+"/"+policy, "")
	failed := loadBalancerControl(t, instance, http.MethodPut, "/loadbalancers/"+balancer+"/fail-operation")
	status := caller.status(t, "l7policies", "l7policy", policy)
	parent := caller.status(t, "listeners", "listener", listener)
	reset, _, _ := request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	_, listed := newLoadBalancerCaller(t, instance).send(t, http.MethodGet, l7PoliciesPath, "")

	assert.Equal(t, http.StatusConflict, refused)
	assert.Equal(t, "Load Balancer "+balancer+" is immutable and cannot be updated.", fault["faultstring"])
	assert.Equal(t, http.StatusNoContent, failed)
	assert.Equal(t, "ERROR", status)
	assert.Equal(t, "ACTIVE", parent)
	assert.Equal(t, http.StatusNoContent, reset)
	assert.Empty(t, listed["l7policies"])
}
