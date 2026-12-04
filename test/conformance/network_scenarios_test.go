package conformance

import (
	"context"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkLifecycle(t *testing.T, env *Env) {
	client := env.Primary().Network()
	network, subnet := createNetworkWithSubnet(t, env, client)
	port, err := ports.Create(env.Ctx(), client, ports.CreateOpts{
		Name:      env.Name("port"),
		NetworkID: network.ID,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("port "+port.ID, func(ctx context.Context) error {
		return ports.Delete(ctx, client, port.ID).ExtractErr()
	})

	fetchedNetwork, err := networks.Get(env.Ctx(), client, network.ID).Extract()
	require.NoError(t, err)
	fetchedSubnet, err := subnets.Get(env.Ctx(), client, subnet.ID).Extract()
	require.NoError(t, err)
	fetchedPort, err := ports.Get(env.Ctx(), client, port.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, []string{subnet.ID}, fetchedNetwork.Subnets)
	assert.Equal(t, "192.0.2.0/24", fetchedSubnet.CIDR)
	require.Len(t, fetchedPort.FixedIPs, 1)
	assert.Equal(t, subnet.ID, fetchedPort.FixedIPs[0].SubnetID)

	networkPages, err := networks.List(client, networks.ListOpts{Name: network.Name}).AllPages(env.Ctx())
	require.NoError(t, err)
	listedNetworks, err := networks.ExtractNetworks(networkPages)
	require.NoError(t, err)
	subnetPages, err := subnets.List(client, subnets.ListOpts{NetworkID: network.ID}).AllPages(env.Ctx())
	require.NoError(t, err)
	listedSubnets, err := subnets.ExtractSubnets(subnetPages)
	require.NoError(t, err)
	portPages, err := ports.List(client, ports.ListOpts{Name: port.Name}).AllPages(env.Ctx())
	require.NoError(t, err)
	listedPorts, err := ports.ExtractPorts(portPages)
	require.NoError(t, err)

	require.Len(t, listedNetworks, 1)
	assert.Equal(t, network.ID, listedNetworks[0].ID)
	require.Len(t, listedSubnets, 1)
	assert.Equal(t, subnet.ID, listedSubnets[0].ID)
	require.Len(t, listedPorts, 1)
	assert.Equal(t, port.ID, listedPorts[0].ID)

	_, err = networks.Get(env.Ctx(), env.Alt().Network(), network.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	require.NoError(t, ports.Delete(env.Ctx(), client, port.ID).ExtractErr())
	require.NoError(t, subnets.Delete(env.Ctx(), client, subnet.ID).ExtractErr())
	require.NoError(t, networks.Delete(env.Ctx(), client, network.ID).ExtractErr())
	_, err = networks.Get(env.Ctx(), client, network.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func createNetworkWithSubnet(t *testing.T, env *Env, client *gophercloud.ServiceClient) (*networks.Network, *subnets.Subnet) {
	t.Helper()
	network, err := networks.Create(env.Ctx(), client, networks.CreateOpts{Name: env.Name("network")}).Extract()
	require.NoError(t, err)
	env.Cleanup("network "+network.ID, func(ctx context.Context) error {
		return networks.Delete(ctx, client, network.ID).ExtractErr()
	})

	subnet, err := subnets.Create(env.Ctx(), client, subnets.CreateOpts{
		Name:      env.Name("subnet"),
		NetworkID: network.ID,
		CIDR:      "192.0.2.0/24",
		IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("subnet "+subnet.ID, func(ctx context.Context) error {
		return subnets.Delete(ctx, client, subnet.ID).ExtractErr()
	})
	return network, subnet
}
