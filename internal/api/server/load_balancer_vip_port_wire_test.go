package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const portPrefix = "/network/v2.0/ports/"

type vipPortFixture struct {
	loadBalancerCaller
	admin loadBalancerCaller
	id    string
	path  string
	port  string
	group string
}

func newVIPPortFixture(t *testing.T) vipPortFixture {
	t.Helper()
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	balancer := caller.balancer(t, caller.subnet(t), "web")
	group := caller.create(t, "/network/v2.0/security-groups", "security_group",
		`{"security_group":{"name":"vip"}}`)["id"].(string)
	id := balancer["id"].(string)
	return vipPortFixture{
		loadBalancerCaller: caller,
		admin:              loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID},
		id:                 id, path: loadBalancerPath + "/loadbalancers/" + id,
		port: balancer["vip_port_id"].(string), group: group,
	}
}

func (f vipPortFixture) control(t *testing.T, path string) {
	t.Helper()
	require.Equal(t, http.StatusNoContent, loadBalancerControl(t, f.instance, http.MethodPut, path))
}

func (f vipPortFixture) removePort(t *testing.T) {
	t.Helper()
	status, answer := f.send(t, http.MethodDelete, portPrefix+f.port, "")
	require.Equal(t, http.StatusNoContent, status, "%v", answer)
}

func (f vipPortFixture) failover(t *testing.T) {
	t.Helper()
	status, answer := f.admin.send(t, http.MethodPut, f.path+"/failover", "")
	require.Equal(t, http.StatusAccepted, status, "%v", answer)
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/api/drivers/amphora_driver/v2/driver.py#L169-L185
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/flows/load_balancer_flows.py#L380-L394
func TestLoadBalancerUpdateReachesTheVIPPortWhenItsWorkFinishes(t *testing.T) {
	f := newVIPPortFixture(t)
	original := f.show(t, portPrefix+f.port, "port")["security_groups"]
	groups := fmt.Sprintf(`{"loadbalancer":{"vip_sg_ids":[%q]}}`, f.group)
	f.control(t, "/hold-operations")

	accepted, _ := f.send(t, http.MethodPut, f.path, groups)
	held := f.show(t, portPrefix+f.port, "port")["security_groups"]
	f.control(t, "/loadbalancers/"+f.id+"/fail-operation")
	failed := f.show(t, portPrefix+f.port, "port")["security_groups"]
	f.failover(t)
	f.control(t, "/loadbalancers/"+f.id+"/complete-operation")
	finished := f.show(t, portPrefix+f.port, "port")["security_groups"]

	assert.Equal(t, http.StatusOK, accepted)
	assert.Equal(t, original, held)
	assert.Equal(t, original, failed)
	assert.Equal(t, []any{f.group}, finished)
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/flows/load_balancer_flows.py#L385-L390
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/flows/load_balancer_flows.py#L472-L492
// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/network/drivers/neutron/allowed_address_pairs.py#L642-L708
func TestLoadBalancerWithoutItsVIPPortRecoversByFailover(t *testing.T) {
	f := newVIPPortFixture(t)
	f.removePort(t)

	status, updated := f.send(t, http.MethodPut, f.path,
		fmt.Sprintf(`{"loadbalancer":{"vip_sg_ids":[%q]}}`, f.group))
	broken := f.show(t, f.path, "loadbalancer")
	f.failover(t)
	recovered := f.show(t, f.path, "loadbalancer")
	port := f.show(t, portPrefix+recovered["vip_port_id"].(string), "port")
	deleted, _ := f.send(t, http.MethodDelete, f.path, "")
	gone, _ := f.send(t, http.MethodGet, portPrefix+port["id"].(string), "")

	require.Equal(t, http.StatusOK, status, "%v", updated)
	assert.Equal(t, "PENDING_UPDATE", updated["loadbalancer"].(map[string]any)["provisioning_status"])
	assert.Equal(t, "ERROR", broken["provisioning_status"])
	assert.Equal(t, "ACTIVE", recovered["provisioning_status"])
	assert.NotEqual(t, f.port, port["id"])
	assert.Equal(t, broken["vip_address"], recovered["vip_address"])
	assert.Equal(t, recovered["vip_address"], port["fixed_ips"].([]any)[0].(map[string]any)["ip_address"])
	assert.Equal(t, "lb-"+f.id, port["device_id"])
	assert.Equal(t, []any{f.group}, port["security_groups"])
	assert.Equal(t, http.StatusNoContent, deleted)
	assert.Equal(t, http.StatusNotFound, gone)
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/network/drivers/neutron/allowed_address_pairs.py#L686-L700
func TestLoadBalancerFailoverFailsWhenTheVIPAddressIsTaken(t *testing.T) {
	f := newVIPPortFixture(t)
	port := f.show(t, portPrefix+f.port, "port")
	address := port["fixed_ips"].([]any)[0].(map[string]any)["ip_address"]
	f.removePort(t)
	thief := f.create(t, "/network/v2.0/ports", "port", fmt.Sprintf(
		`{"port":{"network_id":%q,"fixed_ips":[{"ip_address":%q}]}}`, port["network_id"], address))["id"].(string)

	f.failover(t)
	failed := f.show(t, f.path, "loadbalancer")
	freed, _ := f.send(t, http.MethodDelete, portPrefix+thief, "")
	f.failover(t)
	recovered := f.show(t, f.path, "loadbalancer")

	assert.Equal(t, "ERROR", failed["provisioning_status"])
	assert.Equal(t, f.port, failed["vip_port_id"])
	require.Equal(t, http.StatusNoContent, freed)
	assert.Equal(t, "ACTIVE", recovered["provisioning_status"])
	assert.Equal(t, address, recovered["vip_address"])
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/flows/load_balancer_flows.py#L65-L81
func TestHeldLoadBalancerCreationRebuildsAMissingVIPPort(t *testing.T) {
	f := newVIPPortFixture(t)
	subnet := f.show(t, f.path, "loadbalancer")["vip_subnet_id"].(string)
	f.control(t, "/hold-operations")
	created := f.balancer(t, subnet, "held")
	path := loadBalancerPath + "/loadbalancers/" + created["id"].(string)
	removed, _ := f.send(t, http.MethodDelete, portPrefix+created["vip_port_id"].(string), "")
	require.Equal(t, http.StatusNoContent, removed)

	f.control(t, "/loadbalancers/"+created["id"].(string)+"/complete-operation")

	finished := f.show(t, path, "loadbalancer")
	port := f.show(t, portPrefix+finished["vip_port_id"].(string), "port")
	assert.Equal(t, "ACTIVE", finished["provisioning_status"])
	assert.Equal(t, created["vip_address"], finished["vip_address"])
	assert.Equal(t, "octavia-lb-"+created["id"].(string), port["name"])
}
