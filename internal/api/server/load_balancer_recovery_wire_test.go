package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (c loadBalancerCaller) listener(t *testing.T, balancerID string, port int) string {
	t.Helper()
	return c.create(t, loadBalancerPath+"/listeners", "listener", fmt.Sprintf(
		`{"listener":{"loadbalancer_id":%q,"protocol":"HTTP","protocol_port":%d}}`,
		balancerID, port))["id"].(string)
}

func (c loadBalancerCaller) status(t *testing.T, collection, name, id string) any {
	t.Helper()
	return c.show(t, loadBalancerPath+"/"+collection+"/"+id, name)["provisioning_status"]
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/network/drivers/neutron/allowed_address_pairs.py#L511-L524
func TestLoadBalancerPutsSecurityGroupsOnASuppliedPort(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	network := caller.show(t, "/network/v2.0/subnets/"+caller.subnet(t), "subnet")["network_id"]
	port := caller.create(t, "/network/v2.0/ports", "port", fmt.Sprintf(`{"port":{"network_id":%q}}`, network))
	group := caller.create(t, "/network/v2.0/security-groups", "security_group",
		`{"security_group":{"name":"vip"}}`)["id"]
	portPath := "/network/v2.0/ports/" + port["id"].(string)
	create := func(children string) (int, map[string]any) {
		return caller.send(t, http.MethodPost, loadBalancerPath+"/loadbalancers", fmt.Sprintf(
			`{"loadbalancer":{"vip_port_id":%q,"vip_sg_ids":[%q]%s}}`, port["id"], group, children))
	}

	refused, _ := create(`,"pools":[{"name":"incomplete"}]`)
	untouched := caller.show(t, portPath, "port")["security_groups"]
	created, answer := create("")
	secured := caller.show(t, portPath, "port")["security_groups"]

	assert.Equal(t, http.StatusBadRequest, refused)
	assert.Equal(t, port["security_groups"], untouched)
	require.Equal(t, http.StatusCreated, created, "%v", answer)
	assert.Equal(t, []any{group}, secured)
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/tasks/lifecycle_tasks.py#L142-L160
func TestFailedListenerCreationBreaksEveryListener(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	id := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	first := caller.listener(t, id, 80)
	require.Equal(t, http.StatusNoContent, loadBalancerControl(t, instance, http.MethodPut, "/hold-operations"))
	second := caller.listener(t, id, 81)

	failed := loadBalancerControl(t, instance, http.MethodPut, "/loadbalancers/"+id+"/fail-operation")

	require.Equal(t, http.StatusNoContent, failed)
	assert.Equal(t, "ERROR", caller.status(t, "listeners", "listener", first))
	assert.Equal(t, "ERROR", caller.status(t, "listeners", "listener", second))
	assert.Equal(t, "ACTIVE", caller.status(t, "loadbalancers", "loadbalancer", id))
}

// https://github.com/openstack/octavia/blob/3a4942cab2dcfb33753e8ae148825bcd5d768e3c/octavia/controller/worker/v2/tasks/database_tasks.py#L1043-L1053
func TestLoadBalancerFailoverRecoversFailedChildren(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	admin := loadBalancerCaller{instance: instance, token: issueAdminToken(t, instance, "").ID}
	id := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	require.Equal(t, http.StatusNoContent, loadBalancerControl(t, instance, http.MethodPut, "/hold-operations"))
	pool := caller.create(t, loadBalancerPath+"/pools", "pool", fmt.Sprintf(
		`{"pool":{"loadbalancer_id":%q,"protocol":"HTTP","lb_algorithm":"ROUND_ROBIN"}}`, id))["id"].(string)
	failed := loadBalancerControl(t, instance, http.MethodPut, "/loadbalancers/"+id+"/fail-operation")
	require.Equal(t, http.StatusNoContent, failed)
	require.Equal(t, "ERROR", caller.status(t, "pools", "pool", pool))

	started, _ := admin.send(t, http.MethodPut, loadBalancerPath+"/loadbalancers/"+id+"/failover", "")
	during := caller.status(t, "pools", "pool", pool)
	finished := loadBalancerControl(t, instance, http.MethodPut, "/loadbalancers/"+id+"/complete-operation")

	assert.Equal(t, http.StatusAccepted, started)
	assert.Equal(t, "ERROR", during)
	assert.Equal(t, http.StatusNoContent, finished)
	assert.Equal(t, "ACTIVE", caller.status(t, "pools", "pool", pool))
}
