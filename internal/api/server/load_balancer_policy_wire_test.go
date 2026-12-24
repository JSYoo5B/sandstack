package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/octavia/tree/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/policies
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/v2/controllers/base.py#L205-L232
func TestLoadBalancerDefaultPolicyWire(t *testing.T) {
	instance := startLoadBalancerServer(t)
	owner := newLoadBalancerCaller(t, instance)
	_, projectID := primaryComputeToken(t, instance)
	tokens := issuePolicyTokens(t, instance, projectID)
	subnetID := owner.subnet(t)
	create := func(path, name, body string) string {
		return owner.create(t, loadBalancerPath+path, name, `{"`+name+`":`+body+`}`)["id"].(string)
	}
	port := 2000
	balancer := func() string {
		return create("/loadbalancers", "loadbalancer", fmt.Sprintf(`{"vip_subnet_id":%q}`, subnetID))
	}
	balancerID := balancer()
	listener := func() string {
		port++
		return create("/listeners", "listener", fmt.Sprintf(
			`{"loadbalancer_id":%q,"protocol":"HTTP","protocol_port":%d}`, balancerID, port))
	}
	pool := func() string {
		return create("/pools", "pool", fmt.Sprintf(
			`{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}`, balancerID))
	}
	listenerID, poolID := listener(), pool()
	member := func() string {
		port++
		return create("/pools/"+poolID+"/members", "member", fmt.Sprintf(
			`{"address":"192.0.2.9","protocol_port":%d}`, port))
	}
	monitor := func() string {
		return create("/healthmonitors", "healthmonitor", fmt.Sprintf(
			`{"pool_id":%q,"type":"TCP","delay":5,"timeout":2,"max_retries":2}`, pool()))
	}
	policy := func() string {
		return create("/l7policies", "l7policy", fmt.Sprintf(`{"listener_id":%q,"action":"REJECT"}`, listenerID))
	}
	policyID := policy()
	const ruleBody = `{"type":"PATH","compare_type":"EQUAL_TO","value":"/"}`
	rule := func() string { return create("/l7policies/"+policyID+"/rules", "rule", ruleBody) }
	fresh := func(create func() string) func() []string {
		return func() []string { return []string{"{id}", create()} }
	}
	flavorProfile := func() string {
		return loadBalancerCaller{instance: instance, token: tokens.byCaller["admin"]}.create(t,
			loadBalancerPath+"/flavorprofiles", "flavorprofile",
			`{"flavorprofile":{"name":"p","provider_name":"amphora","flavor_data":"{}"}}`)["id"].(string)
	}
	quota := func() []string {
		status, answer := loadBalancerCaller{instance: instance, token: tokens.byCaller["admin"]}.send(t,
			http.MethodPut, loadBalancerPath+"/quotas/"+projectID, `{"quota":{"pool":-1}}`)
		assert.Equal(t, http.StatusAccepted, status, "%v", answer)
		return nil
	}

	// None of Octavia's API rules limits the scope of a token, so the admin role
	// counts in a domain or system token too.
	var (
		//                      reader member manager admin service otherAdmin other domain system unscoped
		list       = policyAnswers{0, 0, 0, 0, 403, 0, 0, 0, 0, 403}
		read       = policyAnswers{0, 0, 0, 0, 403, 0, 403, 0, 0, 403}
		readMember = policyAnswers{0, 0, 0, 0, 0, 0, 403, 0, 0, 403}
		write      = policyAnswers{403, 0, 0, 0, 403, 0, 403, 0, 0, 403}
		admins     = policyAnswers{403, 403, 403, 0, 403, 0, 403, 0, 0, 403}
		unknown    = policyAnswers{404, 404, 404, 404, 404, 404, 404, 404, 404, 404}
	)
	var (
		balancerPath, listenerPath = "/loadbalancers/" + balancerID, "/listeners/" + listenerID
		poolPath, policyPath       = "/pools/" + poolID, "/l7policies/" + policyID
		memberPath                 = poolPath + "/members/" + member()
		monitorPath                = "/healthmonitors/" + monitor()
		rulePath                   = policyPath + "/rules/" + rule()
		quotaPath                  = "/quotas/" + projectID
	)
	const (
		get, post, put, remove = http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete
		absent                 = "00000000-0000-4000-8000-000000000000"
	)
	checkPolicyRoutes(t, instance, loadBalancerPath, tokens, []policyRoute{
		{method: get, path: "/loadbalancers", served: 200, answers: list},
		{method: get, path: "/loadbalancers?project_id=" + projectID, served: 200, answers: read},
		{method: post, path: "/loadbalancers", served: 201, answers: write, body: fmt.Sprintf(
			`{"loadbalancer":{"project_id":%q,"vip_subnet_id":%q}}`, projectID, subnetID)},
		// Without a project in the request or the token, the request is invalid.
		// The other project passes the policy, but does not see the subnet.
		{method: post, path: "/loadbalancers", served: 201,
			answers: policyAnswers{403, 0, 0, 0, 403, 0, 400, 400, 400, 400},
			body:    fmt.Sprintf(`{"loadbalancer":{"vip_subnet_id":%q}}`, subnetID)},
		{method: get, path: balancerPath, served: 200, answers: read},
		{method: put, path: balancerPath, served: 200, answers: write, body: `{"loadbalancer":{"name":"x"}}`},
		{method: put, path: balancerPath, served: 200, answers: write, body: `{"loadbalancer":{"vip_sg_ids":[]}}`},
		{method: remove, path: "/loadbalancers/{id}", served: 204, answers: write, fresh: fresh(balancer)},
		{method: get, path: balancerPath + "/status", served: 200, answers: read},
		{method: get, path: balancerPath + "/statuses", served: 200, answers: read},
		{method: get, path: balancerPath + "/stats", served: 200, answers: read},
		{method: put, path: balancerPath + "/failover", served: 202, answers: admins},
		{method: get, path: "/loadbalancers/" + absent, answers: unknown},
		{method: remove, path: "/loadbalancers/" + absent, answers: unknown},

		{method: get, path: "/listeners", served: 200, answers: list},
		{method: post, path: "/listeners", served: 201, answers: write, body: fmt.Sprintf(
			`{"listener":{"loadbalancer_id":%q,"protocol":"HTTP","protocol_port":{n}}}`, balancerID)},
		{method: get, path: listenerPath, served: 200, answers: read},
		{method: put, path: listenerPath, served: 200, answers: write, body: `{"listener":{"name":"x"}}`},
		{method: remove, path: "/listeners/{id}", served: 204, answers: write, fresh: fresh(listener)},
		{method: get, path: listenerPath + "/stats", served: 200, answers: read},

		{method: get, path: "/pools", served: 200, answers: list},
		{method: post, path: "/pools", served: 201, answers: write, body: fmt.Sprintf(
			`{"pool":{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}}`, balancerID)},
		{method: get, path: poolPath, served: 200, answers: read},
		{method: put, path: poolPath, served: 200, answers: write, body: `{"pool":{"name":"x"}}`},
		{method: remove, path: "/pools/{id}", served: 204, answers: write, fresh: fresh(pool)},

		{method: get, path: poolPath + "/members", served: 200, answers: readMember},
		{method: post, path: poolPath + "/members", served: 201, answers: write,
			body: `{"member":{"address":"192.0.2.8","protocol_port":{n}}}`},
		{method: put, path: poolPath + "/members?additive_only=true", served: 202, answers: write,
			body: `{"members":[]}`},
		{method: get, path: memberPath, served: 200, answers: read},
		{method: put, path: memberPath, served: 200, answers: write, body: `{"member":{"name":"x"}}`},
		{method: remove, path: poolPath + "/members/{id}", served: 204, answers: write, fresh: fresh(member)},

		{method: get, path: "/healthmonitors", served: 200, answers: list},
		{method: post, path: "/healthmonitors", served: 201, answers: write, fresh: fresh(pool),
			body: `{"healthmonitor":{"pool_id":"{id}","type":"TCP","delay":5,"timeout":2,"max_retries":2}}`},
		{method: get, path: monitorPath, served: 200, answers: read},
		{method: put, path: monitorPath, served: 200, answers: write, body: `{"healthmonitor":{"name":"x"}}`},
		{method: remove, path: "/healthmonitors/{id}", served: 204, answers: write, fresh: fresh(monitor)},

		{method: get, path: "/l7policies", served: 200, answers: list},
		{method: post, path: "/l7policies", served: 201, answers: write, body: fmt.Sprintf(
			`{"l7policy":{"listener_id":%q,"action":"REJECT"}}`, listenerID)},
		{method: get, path: policyPath, served: 200, answers: read},
		{method: put, path: policyPath, served: 200, answers: write, body: `{"l7policy":{"name":"x"}}`},
		{method: remove, path: "/l7policies/{id}", served: 204, answers: write, fresh: fresh(policy)},
		{method: get, path: policyPath + "/rules", served: 200, answers: read},
		{method: post, path: policyPath + "/rules", served: 201, answers: write, body: `{"rule":` + ruleBody + `}`},
		{method: get, path: rulePath, served: 200, answers: read},
		{method: put, path: rulePath, served: 200, answers: write, body: `{"rule":{"value":"/x"}}`},
		{method: remove, path: policyPath + "/rules/{id}", served: 204, answers: write, fresh: fresh(rule)},

		{method: get, path: "/quotas", served: 200, answers: list},
		{method: get, path: quotaPath, served: 200, answers: read},
		{method: get, path: quotaPath + "/default", served: 200, answers: read},
		{method: put, path: quotaPath, served: 202, answers: admins, body: `{"quota":{"pool":-1}}`},
		{method: remove, path: quotaPath, served: 202, answers: admins, fresh: quota},

		{method: get, path: "/providers", served: 200, answers: list},
		{method: get, path: "/providers/amphora/availability_zone_capabilities", served: 200, answers: admins},
		{method: get, path: "/providers/amphora/flavor_capabilities", served: 200, answers: admins},
		{method: get, path: "/flavors", served: 200, answers: list},
		{method: get, path: "/flavors/" + absent, served: 404, answers: list},
		{method: post, path: "/flavors", served: 201, answers: admins, fresh: fresh(flavorProfile),
			body: `{"flavor":{"name":"{n}","flavor_profile_id":"{id}"}}`},
		{method: put, path: "/flavors/" + absent, served: 404, answers: admins, body: `{"flavor":{"name":"x"}}`},
		{method: remove, path: "/flavors/" + absent, served: 404, answers: admins},
		{method: get, path: "/flavorprofiles", served: 200, answers: admins},
		{method: get, path: "/flavorprofiles/" + absent, served: 404, answers: admins},
		{method: post, path: "/flavorprofiles", served: 201, answers: admins,
			body: `{"flavorprofile":{"name":"{n}","provider_name":"amphora","flavor_data":"{}"}}`},
		{method: put, path: "/flavorprofiles/" + absent, served: 404, answers: admins,
			body: `{"flavorprofile":{"name":"x"}}`},
		{method: remove, path: "/flavorprofiles/" + absent, served: 404, answers: admins},
		{method: get, path: "/availabilityzones", served: 200, answers: list},
		{method: remove, path: "/availabilityzones/absent", served: 404, answers: admins},
		{method: get, path: "/availabilityzoneprofiles", served: 200, answers: admins},
		{method: post, path: "/availabilityzoneprofiles", served: 201, answers: admins,
			body: `{"availability_zone_profile":{"name":"{n}","provider_name":"amphora","availability_zone_data":"{}"}}`},
		{method: remove, path: "/availabilityzoneprofiles/" + absent, served: 404, answers: admins},
	})
}

// Resources that belong to no project match a token without one, so a domain's
// reader sees what is offered, but has no project to list.
func TestLoadBalancerDomainReaderPolicyWire(t *testing.T) {
	instance := startLoadBalancerServer(t)
	reader := loadBalancerCaller{
		instance: instance, token: issueDomainRoleToken(t, instance, "balancer-domain-reader", readerRoleID),
	}

	providers, _ := reader.send(t, http.MethodGet, loadBalancerPath+"/providers", "")
	flavors, _ := reader.send(t, http.MethodGet, loadBalancerPath+"/flavors", "")
	balancers, _ := reader.send(t, http.MethodGet, loadBalancerPath+"/loadbalancers", "")
	profiles, _ := reader.send(t, http.MethodGet, loadBalancerPath+"/flavorprofiles", "")

	assert.Equal(t, http.StatusOK, providers)
	assert.Equal(t, http.StatusOK, flavors)
	assert.Equal(t, http.StatusForbidden, balancers)
	assert.Equal(t, http.StatusForbidden, profiles)
}
