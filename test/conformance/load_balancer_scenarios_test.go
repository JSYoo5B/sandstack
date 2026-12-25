package conformance

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/listeners"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/loadbalancers"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/monitors"
	"github.com/gophercloud/gophercloud/v2/openstack/loadbalancer/v2/pools"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadBalancerLifecycle(t *testing.T, env *Env) {
	env.RequireService("load-balancer", openstack.NewLoadBalancerV2)
	client := env.Primary().LoadBalancer()
	ctx := env.Ctx()
	subnetID := createLoadBalancerSubnet(t, env)
	balancer := createLoadBalancer(t, env, client, loadbalancers.CreateOpts{
		Name: env.Name("balancer"), VipSubnetID: subnetID, Description: "conformance",
	})

	listener, err := listeners.Create(ctx, client, listeners.CreateOpts{
		Name: env.Name("http"), LoadbalancerID: balancer.ID, Protocol: listeners.ProtocolHTTP, ProtocolPort: 80,
	}).Extract()
	require.NoError(t, err)
	waitForBalancer(env, client, balancer.ID)
	pool, err := pools.Create(ctx, client, pools.CreateOpts{
		Name: env.Name("pool"), ListenerID: listener.ID, Protocol: pools.ProtocolHTTP,
		LBMethod: pools.LBMethodRoundRobin,
	}).Extract()
	require.NoError(t, err)
	waitForBalancer(env, client, balancer.ID)
	member, err := pools.CreateMember(ctx, client, pool.ID, pools.CreateMemberOpts{
		Name: env.Name("member"), Address: "192.0.2.10", ProtocolPort: 8080, SubnetID: subnetID,
	}).Extract()
	require.NoError(t, err)
	waitForBalancer(env, client, balancer.ID)
	_, err = monitors.Create(ctx, client, monitors.CreateOpts{
		Name: env.Name("monitor"), PoolID: pool.ID, Type: monitors.TypeHTTP, Delay: 5, Timeout: 3, MaxRetries: 3,
	}).Extract()
	require.NoError(t, err)
	waitForBalancer(env, client, balancer.ID)
	weight := 5
	updated, err := pools.UpdateMember(ctx, client, pool.ID, member.ID, pools.UpdateMemberOpts{Weight: &weight}).Extract()
	require.NoError(t, err)
	assert.Equal(t, weight, updated.Weight)
	waitForBalancer(env, client, balancer.ID)

	pages, err := listeners.List(client, listeners.ListOpts{LoadbalancerID: balancer.ID}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := listeners.ExtractListeners(pages)
	require.NoError(t, err)
	assert.Len(t, listed, 1)
	pages, err = loadbalancers.List(client, loadbalancers.ListOpts{Name: env.Name("balancer")}).AllPages(ctx)
	require.NoError(t, err)
	balancers, err := loadbalancers.ExtractLoadBalancers(pages)
	require.NoError(t, err)
	assert.Len(t, balancers, 1)

	_, duplicateErr := listeners.Create(ctx, client, listeners.CreateOpts{
		LoadbalancerID: balancer.ID, Protocol: listeners.ProtocolHTTP, ProtocolPort: 80,
	}).Extract()
	assertStatusCode(t, duplicateErr, http.StatusConflict)
	_, mismatchErr := pools.Create(ctx, client, pools.CreateOpts{
		LoadbalancerID: balancer.ID, Protocol: pools.ProtocolHTTP, LBMethod: "NOT_A_METHOD",
	}).Extract()
	assertStatusCode(t, mismatchErr, http.StatusBadRequest)
	assertStatusCode(t,
		loadbalancers.Delete(ctx, client, balancer.ID, loadbalancers.DeleteOpts{}).ExtractErr(),
		http.StatusBadRequest)
	_, foreignErr := loadbalancers.Get(ctx, env.Alt().LoadBalancer(), balancer.ID).Extract()
	assertStatusCode(t, foreignErr, http.StatusForbidden)

	require.NoError(t, loadbalancers.Delete(
		ctx, client, balancer.ID, loadbalancers.DeleteOpts{Cascade: true}).ExtractErr())
	env.PollUntilGone("deleted load balancer", func(ctx context.Context) error {
		return loadbalancers.Get(ctx, client, balancer.ID).Err
	})
}

func createLoadBalancerSubnet(t *testing.T, env *Env) string {
	t.Helper()
	client := env.Primary().Network()
	network, err := networks.Create(env.Ctx(), client, networks.CreateOpts{Name: env.Name("network")}).Extract()
	require.NoError(t, err)
	env.Cleanup("network "+network.ID, func(ctx context.Context) error {
		return networks.Delete(ctx, client, network.ID).ExtractErr()
	})
	subnet, err := subnets.Create(env.Ctx(), client, subnets.CreateOpts{
		NetworkID: network.ID, Name: env.Name("subnet"), CIDR: "10.64.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	return subnet.ID
}

func createLoadBalancer(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, opts loadbalancers.CreateOpts,
) *loadbalancers.LoadBalancer {
	t.Helper()
	balancer, err := loadbalancers.Create(env.Ctx(), client, opts).Extract()
	require.NoError(t, err)
	env.Cleanup("load balancer "+balancer.ID, func(ctx context.Context) error {
		err := gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
			current, err := loadbalancers.Get(ctx, client, balancer.ID).Extract()
			if err != nil {
				return false, err
			}
			return current.ProvisioningStatus == "ACTIVE" || current.ProvisioningStatus == "ERROR", nil
		})
		if err != nil {
			return err
		}
		err = loadbalancers.Delete(ctx, client, balancer.ID, loadbalancers.DeleteOpts{Cascade: true}).ExtractErr()
		if err != nil {
			return err
		}
		return waitUntilGone(ctx, func(ctx context.Context) error {
			return loadbalancers.Get(ctx, client, balancer.ID).Err
		})
	})
	waitForBalancer(env, client, balancer.ID)
	return balancer
}

func waitForBalancer(env *Env, client *gophercloud.ServiceClient, id string) {
	env.t.Helper()
	env.Poll("active load balancer", func(ctx context.Context) error {
		return gophercloud.WaitFor(ctx, func(ctx context.Context) (bool, error) {
			current, err := loadbalancers.Get(ctx, client, id).Extract()
			if err != nil {
				return false, err
			}
			if current.ProvisioningStatus == "ERROR" {
				return false, fmt.Errorf("load balancer %s is in ERROR", id)
			}
			return current.ProvisioningStatus == "ACTIVE", nil
		})
	})
}
