package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/listeners"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/loadbalancers"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/monitors"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/pools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadBalancerHealthAndStatisticsControls(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	client, err := openstack.NewLoadBalancerV2(
		authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	balancerID := caller.balancer(t, caller.subnet(t), "web")["id"].(string)
	listenerID := caller.listener(t, balancerID, 80)
	pool, err := pools.Create(t.Context(), client, pools.CreateOpts{
		ListenerID: listenerID, Protocol: pools.ProtocolHTTP, LBMethod: pools.LBMethodRoundRobin,
	}).Extract()
	require.NoError(t, err)
	member, err := pools.CreateMember(t.Context(), client, pool.ID, pools.CreateMemberOpts{
		Address: "192.0.2.50", ProtocolPort: 8080,
	}).Extract()
	require.NoError(t, err)
	set := func(path, body string) int {
		status, _, _ := request(t, instance, http.MethodPut, loadBalancerControlsPath+path, body, adminHeaders)
		return status
	}
	health, usage := "/members/"+member.ID+"/operating-status", "/listeners/"+listenerID+"/statistics"
	const failing = `{"operating_status":"ERROR"}`

	unmonitored := set(health, failing)
	_, err = monitors.Create(t.Context(), client, monitors.CreateOpts{
		PoolID: pool.ID, Type: monitors.TypeHTTP, Delay: 5, Timeout: 3, MaxRetries: 3,
	}).Extract()
	require.NoError(t, err)
	failed := set(health, failing)
	broken, err := loadbalancers.Get(t.Context(), client, balancerID).Extract()
	require.NoError(t, err)
	down, err := pools.GetMember(t.Context(), client, pool.ID, member.ID).Extract()
	require.NoError(t, err)
	recovered := set(health, `{"operating_status":"ONLINE"}`)
	working, err := loadbalancers.Get(t.Context(), client, balancerID).Extract()
	require.NoError(t, err)
	counted := set(usage, `{"bytes_in":10,"bytes_out":20,"active_connections":1,"total_connections":3}`)
	total, err := loadbalancers.GetStats(t.Context(), client, balancerID).Extract()
	require.NoError(t, err)
	listener, err := listeners.GetStats(t.Context(), client, listenerID).Extract()
	require.NoError(t, err)

	assert.Equal(t, http.StatusConflict, unmonitored)
	assert.Equal(t, http.StatusNoContent, failed)
	assert.Equal(t, "ERROR", broken.OperatingStatus)
	assert.Equal(t, "ACTIVE", broken.ProvisioningStatus)
	assert.Equal(t, "ERROR", down.OperatingStatus)
	assert.Equal(t, http.StatusNoContent, recovered)
	assert.Equal(t, "ONLINE", working.OperatingStatus)
	assert.Equal(t, http.StatusNoContent, counted)
	assert.Equal(t, 20, total.BytesOut)
	assert.Equal(t, 3, listener.TotalConnections)

	for path, body := range map[string]string{
		health: `{"operating_status":"DEGRADED"}`,
		usage:  `{"bytes_in":-1}`,
	} {
		assert.Equal(t, http.StatusBadRequest, set(path, body), path)
		assert.Equal(t, http.StatusBadRequest, set(path, `{"other":1}`), path)
	}
	assert.Equal(t, http.StatusNotFound, set("/members/none/operating-status", failing))
	assert.Equal(t, http.StatusNotFound, set("/listeners/none/statistics", `{}`))
	assert.Equal(t, http.StatusUnauthorized, func() int {
		status, _, _ := request(t, instance, http.MethodPut, loadBalancerControlsPath+health, failing, nil)
		return status
	}())
}
