package conformance

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/extradhcpopts"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/extraroutes"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/portsecurity"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkPortSecurity(t *testing.T, env *Env) {
	client := env.Primary().Network()
	ctx := env.Ctx()
	network, _ := createNetworkWithSubnet(t, env, client)
	group := createSecurityGroup(t, env, client, "group")
	port := createPortWith(t, env, client, ports.CreateOpts{
		NetworkID:           network.ID,
		SecurityGroups:      &[]string{group.ID},
		AllowedAddressPairs: []ports.AddressPair{{IPAddress: "192.0.2.200"}, {IPAddress: "198.51.100.0/24"}},
	}, "port")

	assert.Len(t, port.AllowedAddressPairs, 2)

	disabled := false
	noGroups := []string{}
	noPairs := []ports.AddressPair{}
	_, err := ports.Update(ctx, client, port.ID, portsecurity.PortUpdateOptsExt{
		UpdateOptsBuilder: ports.UpdateOpts{}, PortSecurityEnabled: &disabled,
	}).Extract()

	assertStatusCode(t, err, http.StatusConflict)

	_, err = ports.Update(ctx, client, port.ID, portsecurity.PortUpdateOptsExt{
		UpdateOptsBuilder:   ports.UpdateOpts{AllowedAddressPairs: &noPairs},
		PortSecurityEnabled: &disabled,
	}).Extract()

	assertStatusCode(t, err, http.StatusConflict)

	var secured struct {
		ports.Port
		portsecurity.PortSecurityExt
	}
	require.NoError(t, ports.Get(ctx, client, port.ID).ExtractInto(&secured))

	assert.True(t, secured.PortSecurityEnabled)
	assert.Len(t, secured.AllowedAddressPairs, 2)

	require.NoError(t, ports.Update(ctx, client, port.ID, portsecurity.PortUpdateOptsExt{
		UpdateOptsBuilder: ports.UpdateOpts{
			AllowedAddressPairs: &noPairs, SecurityGroups: &noGroups,
		},
		PortSecurityEnabled: &disabled,
	}).ExtractInto(&secured))

	assert.False(t, secured.PortSecurityEnabled)
	assert.Empty(t, secured.AllowedAddressPairs)
	assert.Empty(t, secured.SecurityGroups)

	_, err = ports.Update(ctx, client, port.ID, ports.UpdateOpts{
		SecurityGroups: &[]string{group.ID},
	}).Extract()

	assertStatusCode(t, err, http.StatusBadRequest)

	unfiltered := createPortFrom(t, env, client, portsecurity.PortCreateOptsExt{
		CreateOptsBuilder:   ports.CreateOpts{Name: env.Name("unfiltered"), NetworkID: network.ID},
		PortSecurityEnabled: &disabled,
	})

	assert.Empty(t, unfiltered.SecurityGroups)
}

func networkExtraDHCPOptions(t *testing.T, env *Env) {
	client := env.Primary().Network()
	ctx := env.Ctx()
	network, _ := createNetworkWithSubnet(t, env, client)
	port := createPortFrom(t, env, client, extradhcpopts.CreateOptsExt{
		CreateOptsBuilder: ports.CreateOpts{Name: env.Name("port"), NetworkID: network.ID},
		ExtraDHCPOpts: []extradhcpopts.CreateExtraDHCPOpt{
			{OptName: "bootfile-name", OptValue: "pxelinux.0"},
			{OptName: "tftp-server", OptValue: "192.0.2.9"},
		},
	})

	var configured struct {
		ports.Port
		extradhcpopts.ExtraDHCPOptsExt
	}
	require.NoError(t, ports.Get(ctx, client, port.ID).ExtractInto(&configured))

	assert.ElementsMatch(t, []extradhcpopts.ExtraDHCPOpt{
		{OptName: "bootfile-name", OptValue: "pxelinux.0", IPVersion: 4},
		{OptName: "tftp-server", OptValue: "192.0.2.9", IPVersion: 4},
	}, configured.ExtraDHCPOpts)

	bootfile := "ipxe.efi"
	require.NoError(t, ports.Update(ctx, client, port.ID, extradhcpopts.UpdateOptsExt{
		UpdateOptsBuilder: ports.UpdateOpts{},
		ExtraDHCPOpts: []extradhcpopts.UpdateExtraDHCPOpt{
			{OptName: "bootfile-name", OptValue: &bootfile},
			{OptName: "tftp-server"},
		},
	}).Err)
	configured.ExtraDHCPOpts = nil
	require.NoError(t, ports.Get(ctx, client, port.ID).ExtractInto(&configured))

	assert.Equal(t, []extradhcpopts.ExtraDHCPOpt{
		{OptName: "bootfile-name", OptValue: bootfile, IPVersion: 4},
	}, configured.ExtraDHCPOpts)
}

func networkResourceTags(t *testing.T, env *Env) {
	client := env.Primary().Network()
	ctx := env.Ctx()
	network, subnet := createNetworkWithSubnet(t, env, client)
	port := createPort(t, env, client, network.ID, "port")
	other := createPort(t, env, client, network.ID, "other")
	router := createRouter(t, env, client, nil)
	group := createSecurityGroup(t, env, client, "group")

	for _, resource := range []struct{ collection, id string }{
		{"subnets", subnet.ID},
		{"ports", port.ID},
		{"routers", router.ID},
		{"security-groups", group.ID},
	} {
		require.NoError(t, attributestags.Add(ctx, client, resource.collection, resource.id, "blue").ExtractErr())
		require.NoError(t, attributestags.Add(ctx, client, resource.collection, resource.id, "red").ExtractErr())
		tags, err := attributestags.List(ctx, client, resource.collection, resource.id).Extract()
		require.NoError(t, err)

		assert.ElementsMatch(t, []string{"blue", "red"}, tags, resource.collection)

		require.NoError(t, attributestags.Delete(ctx, client, resource.collection, resource.id, "red").ExtractErr())
		present, err := attributestags.Confirm(ctx, client, resource.collection, resource.id, "blue").Extract()
		require.NoError(t, err)
		absent, err := attributestags.Confirm(ctx, client, resource.collection, resource.id, "red").Extract()
		require.NoError(t, err)

		assert.True(t, present, resource.collection)
		assert.False(t, absent, resource.collection)

		err = attributestags.Delete(ctx, client, resource.collection, resource.id, "red").ExtractErr()

		assertStatusCode(t, err, http.StatusNotFound)
	}

	for _, listing := range []struct {
		opts ports.ListOpts
		want string
	}{
		{ports.ListOpts{NetworkID: network.ID, Tags: "blue"}, port.ID},
		{ports.ListOpts{NetworkID: network.ID, TagsAny: "blue,green"}, port.ID},
		{ports.ListOpts{NetworkID: network.ID, NotTags: "blue", Name: env.Name("other")}, other.ID},
	} {
		pages, err := ports.List(client, listing.opts).AllPages(ctx)
		require.NoError(t, err)
		listed, err := ports.ExtractPorts(pages)
		require.NoError(t, err)

		if assert.Len(t, listed, 1) {
			assert.Equal(t, listing.want, listed[0].ID)
		}
	}

	require.NoError(t, attributestags.DeleteAll(ctx, client, "ports", port.ID).ExtractErr())
	cleared, err := ports.Get(ctx, client, port.ID).Extract()
	require.NoError(t, err)

	assert.Empty(t, cleared.Tags)
}

func networkRouterRoutes(t *testing.T, env *Env) {
	client := env.Primary().Network()
	ctx := env.Ctx()
	_, subnet := createNetworkWithSubnet(t, env, client)
	router := createRouter(t, env, client, nil)
	addRouterSubnet(t, env, client, router.ID, subnet.ID)
	noRoutes := []routers.Route{}
	env.Cleanup("routes of router "+router.ID, func(ctx context.Context) error {
		return routers.Update(ctx, client, router.ID, routers.UpdateOpts{Routes: &noRoutes}).Err
	})
	first := routers.Route{DestinationCIDR: "198.51.100.0/24", NextHop: "192.0.2.10"}
	second := routers.Route{DestinationCIDR: "203.0.113.0/24", NextHop: "192.0.2.11"}

	updated, err := routers.Update(ctx, client, router.ID, routers.UpdateOpts{Routes: &[]routers.Route{first}}).Extract()
	require.NoError(t, err)

	assert.Equal(t, []routers.Route{first}, updated.Routes)

	added, err := extraroutes.Add(ctx, client, router.ID, extraroutes.Opts{Routes: &[]routers.Route{second}}).Extract()
	require.NoError(t, err)

	assert.ElementsMatch(t, []routers.Route{first, second}, added.Routes)

	_, err = routers.Update(ctx, client, router.ID, routers.UpdateOpts{
		Routes: &[]routers.Route{{DestinationCIDR: "198.51.100.0/24", NextHop: "203.0.113.1"}},
	}).Extract()

	assertStatusCode(t, err, http.StatusBadRequest)

	err = routers.RemoveInterface(ctx, client, router.ID, routers.RemoveInterfaceOpts{SubnetID: subnet.ID}).Err

	assertStatusCode(t, err, http.StatusConflict)

	removed, err := extraroutes.Remove(ctx, client, router.ID, extraroutes.Opts{Routes: &[]routers.Route{first}}).Extract()
	require.NoError(t, err)

	assert.Equal(t, []routers.Route{second}, removed.Routes)

	cleared, err := routers.Update(ctx, client, router.ID, routers.UpdateOpts{Routes: &noRoutes}).Extract()
	require.NoError(t, err)

	assert.Empty(t, cleared.Routes)
}

func networkDualStack(t *testing.T, env *Env) {
	client := env.Primary().Network()
	ctx := env.Ctx()
	network, subnetV4 := createNetworkWithSubnet(t, env, client)
	subnetV6, err := subnets.Create(ctx, client, subnets.CreateOpts{
		Name:            env.Name("subnet-v6"),
		NetworkID:       network.ID,
		CIDR:            "2001:db8:5c::/64",
		IPVersion:       gophercloud.IPv6,
		IPv6AddressMode: "slaac",
		IPv6RAMode:      "slaac",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("subnet "+subnetV6.ID, func(ctx context.Context) error {
		return subnets.Delete(ctx, client, subnetV6.ID).ExtractErr()
	})

	assert.Equal(t, "slaac", subnetV6.IPv6AddressMode)

	pages, err := subnets.List(client, subnets.ListOpts{NetworkID: network.ID, IPVersion: 6}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := subnets.ExtractSubnets(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, subnetV6.ID, listed[0].ID)

	port := createPort(t, env, client, network.ID, "port")
	addresses := map[string]string{}
	for _, fixed := range port.FixedIPs {
		addresses[fixed.SubnetID] = fixed.IPAddress
	}

	assert.Len(t, addresses, 2)
	assert.True(t, strings.HasPrefix(addresses[subnetV4.ID], "192.0.2."), addresses[subnetV4.ID])
	assert.True(t, strings.HasPrefix(addresses[subnetV6.ID], "2001:db8:5c:"), addresses[subnetV6.ID])

	_, err = ports.Create(ctx, client, ports.CreateOpts{
		Name: env.Name("chosen-address"), NetworkID: network.ID,
		FixedIPs: []ports.IP{{SubnetID: subnetV6.ID, IPAddress: "2001:db8:5c::99"}},
	}).Extract()

	assertStatusCode(t, err, http.StatusBadRequest)
	require.NoError(t, subnets.Delete(ctx, client, subnetV6.ID).ExtractErr())

	remaining, err := ports.Get(ctx, client, port.ID).Extract()
	require.NoError(t, err)

	require.Len(t, remaining.FixedIPs, 1)
	assert.Equal(t, subnetV4.ID, remaining.FixedIPs[0].SubnetID)
}

func createPortFrom(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, opts ports.CreateOptsBuilder,
) *ports.Port {
	t.Helper()
	port, err := ports.Create(env.Ctx(), client, opts).Extract()
	require.NoError(t, err)
	env.Cleanup("port "+port.ID, func(ctx context.Context) error {
		return ports.Delete(ctx, client, port.ID).ExtractErr()
	})
	return port
}
