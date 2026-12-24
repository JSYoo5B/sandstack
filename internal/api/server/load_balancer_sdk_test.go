package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/listeners"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/loadbalancers"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/monitors"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/pools"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/providers"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/quotas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudManagesALoadBalancerTree(t *testing.T) {
	instance := startLoadBalancerServer(t)
	caller := newLoadBalancerCaller(t, instance)
	subnetID := caller.subnet(t)
	client, err := openstack.NewLoadBalancerV2(
		authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	balancer, err := loadbalancers.Create(t.Context(), client, loadbalancers.CreateOpts{
		Name: "web", VipSubnetID: subnetID, Tags: []string{"blue"},
	}).Extract()
	require.NoError(t, err)
	listener, err := listeners.Create(t.Context(), client, listeners.CreateOpts{
		Name: "http", LoadbalancerID: balancer.ID, Protocol: listeners.ProtocolHTTP, ProtocolPort: 80,
		InsertHeaders: map[string]string{"X-Forwarded-For": "true"},
	}).Extract()
	require.NoError(t, err)
	pool, err := pools.Create(t.Context(), client, pools.CreateOpts{
		Name: "backends", ListenerID: listener.ID, Protocol: pools.ProtocolHTTP,
		LBMethod: pools.LBMethodRoundRobin, Persistence: &pools.SessionPersistence{Type: "HTTP_COOKIE"},
	}).Extract()
	require.NoError(t, err)
	monitor, err := monitors.Create(t.Context(), client, monitors.CreateOpts{
		Name: "check", PoolID: pool.ID, Type: monitors.TypeHTTP, Delay: 5, Timeout: 3, MaxRetries: 3,
	}).Extract()
	require.NoError(t, err)
	first, err := pools.CreateMember(t.Context(), client, pool.ID, pools.CreateMemberOpts{
		Name: "first", Address: "192.0.2.50", ProtocolPort: 8080, SubnetID: subnetID,
	}).Extract()
	require.NoError(t, err)

	weight := 5
	updated, err := pools.UpdateMember(t.Context(), client, pool.ID, first.ID,
		pools.UpdateMemberOpts{Weight: &weight}).Extract()
	require.NoError(t, err)
	err = pools.BatchUpdateMembers(t.Context(), client, pool.ID, []pools.BatchUpdateMemberOpts{
		{Address: "192.0.2.50", ProtocolPort: 8080}, {Address: "192.0.2.51", ProtocolPort: 8080},
	}).ExtractErr()
	require.NoError(t, err)
	tree, err := loadbalancers.GetStatuses(t.Context(), client, balancer.ID).Extract()
	require.NoError(t, err)
	stats, err := loadbalancers.GetStats(t.Context(), client, balancer.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "/", monitor.URLPath)
	assert.Equal(t, 5, updated.Weight)
	assert.Zero(t, stats.TotalConnections)
	require.Len(t, tree.Loadbalancer.Listeners, 1)
	require.Len(t, tree.Loadbalancer.Listeners[0].Pools, 1)
	backends := tree.Loadbalancer.Listeners[0].Pools[0]
	assert.Equal(t, "ONLINE", backends.OperatingStatus)
	// Gophercloud expects "healthmonitor" here, but Octavia writes "health_monitor".
	_, raw := caller.send(t, http.MethodGet, loadBalancerPath+"/loadbalancers/"+balancer.ID+"/status", "")
	encoded, err := json.Marshal(raw)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), `"health_monitor":{"id":"`+monitor.ID+`"`)
	require.Len(t, backends.Members, 2)
	assert.Equal(t, "ONLINE", backends.Members[1].OperatingStatus)

	err = loadbalancers.Delete(t.Context(), client, balancer.ID, loadbalancers.DeleteOpts{}).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest))
	err = loadbalancers.Delete(
		t.Context(), client, balancer.ID, loadbalancers.DeleteOpts{Cascade: true}).ExtractErr()
	require.NoError(t, err)
	_, err = loadbalancers.Get(t.Context(), client, balancer.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound))
}

func TestGophercloudCreatesAPopulatedLoadBalancer(t *testing.T) {
	instance := startLoadBalancerServer(t)
	subnetID := newLoadBalancerCaller(t, instance).subnet(t)
	client, err := openstack.NewLoadBalancerV2(
		authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	created, err := loadbalancers.Create(t.Context(), client, loadbalancers.CreateOpts{
		Name: "web", VipSubnetID: subnetID,
		Listeners: []listeners.CreateOpts{{
			Name: "http", Protocol: listeners.ProtocolHTTP, ProtocolPort: 80,
			DefaultPool: &pools.CreateOpts{
				Name: "backends", Protocol: pools.ProtocolHTTP, LBMethod: pools.LBMethodLeastConnections,
				Members: []pools.CreateMemberOpts{{Address: "192.0.2.50", ProtocolPort: 8080}},
			},
		}},
	}).Extract()
	require.NoError(t, err)
	pages, err := listeners.List(client, listeners.ListOpts{LoadbalancerID: created.ID}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := listeners.ExtractListeners(pages)
	require.NoError(t, err)

	require.Len(t, created.Pools, 1)
	require.Len(t, created.Pools[0].Members, 1)
	assert.Equal(t, "192.0.2.50", created.Pools[0].Members[0].Address)
	require.Len(t, listed, 1)
	assert.Equal(t, created.Pools[0].ID, listed[0].DefaultPoolID)
}

func TestGophercloudManagesLoadBalancerQuotas(t *testing.T) {
	instance := startLoadBalancerServer(t)
	member := authenticate(t, instance)
	projectID := tokenProjectID(t, member)
	client, err := openstack.NewLoadBalancerV2(member, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	admin := &gophercloud.ServiceClient{
		ProviderClient: &gophercloud.ProviderClient{TokenID: issueAdminToken(t, instance, "").ID},
		Endpoint:       client.Endpoint, ResourceBase: client.ResourceBase, Type: client.Type,
	}
	none := 0

	_, updateErr := quotas.Update(t.Context(), admin, projectID, quotas.UpdateOpts{Loadbalancer: &none}).Extract()
	require.NoError(t, updateErr)
	limited, err := quotas.Get(t.Context(), client, projectID).Extract()
	require.NoError(t, err)
	_, createErr := loadbalancers.Create(t.Context(), client, loadbalancers.CreateOpts{
		VipSubnetID: newLoadBalancerCaller(t, instance).subnet(t),
	}).Extract()

	assert.Zero(t, limited.Loadbalancer)
	assert.Equal(t, -1, limited.Pool)
	assert.True(t, gophercloud.ResponseCodeIs(createErr, http.StatusForbidden))
}

func TestGophercloudListsLoadBalancerProviders(t *testing.T) {
	instance := startLoadBalancerServer(t)
	client, err := openstack.NewLoadBalancerV2(
		authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	pages, err := providers.List(client, nil).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := providers.ExtractProviders(pages)

	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, "amphora", listed[0].Name)
}
