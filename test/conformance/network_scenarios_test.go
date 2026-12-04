package conformance

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/external"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkLifecycle(t *testing.T, env *Env) {
	client := env.Primary().Network()
	network, subnet := createNetworkWithSubnet(t, env, client)
	port := createPort(t, env, client, network.ID, "port")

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

func networkUpdates(t *testing.T, env *Env) {
	client := env.Primary().Network()
	network, subnet := createNetworkWithSubnet(t, env, client)
	port := createPort(t, env, client, network.ID, "port")

	name := env.Name("network-renamed")
	description := "updated network"
	adminDown := false
	updatedNetwork, err := networks.Update(env.Ctx(), client, network.ID, networks.UpdateOpts{
		Name:         &name,
		Description:  &description,
		AdminStateUp: &adminDown,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, name, updatedNetwork.Name)
	assert.Equal(t, description, updatedNetwork.Description)
	assert.False(t, updatedNetwork.AdminStateUp)

	subnetName := env.Name("subnet-renamed")
	nameservers := []string{"192.0.2.53"}
	updatedSubnet, err := subnets.Update(env.Ctx(), client, subnet.ID, subnets.UpdateOpts{
		Name:           &subnetName,
		DNSNameservers: &nameservers,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, subnetName, updatedSubnet.Name)
	assert.Equal(t, nameservers, updatedSubnet.DNSNameservers)

	portName := env.Name("port-renamed")
	updatedPort, err := ports.Update(env.Ctx(), client, port.ID, ports.UpdateOpts{
		Name:         &portName,
		AdminStateUp: &adminDown,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, portName, updatedPort.Name)
	assert.False(t, updatedPort.AdminStateUp)

	tags, err := attributestags.ReplaceAll(env.Ctx(), client, "networks", network.ID, attributestags.ReplaceAllOpts{
		Tags: []string{"blue", "red"},
	}).Extract()
	require.NoError(t, err)

	assert.ElementsMatch(t, []string{"blue", "red"}, tags)

	tagged, err := networks.Get(env.Ctx(), client, network.ID).Extract()
	require.NoError(t, err)

	assert.ElementsMatch(t, []string{"blue", "red"}, tagged.Tags)
	assert.Equal(t, "ACTIVE", tagged.Status)

	pages, err := networks.List(client, networks.ListOpts{Tags: "blue", Name: name}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, network.ID, listed[0].ID)

	fetchedSubnet, err := subnets.Get(env.Ctx(), client, subnet.ID).Extract()
	require.NoError(t, err)
	fetchedPort, err := ports.Get(env.Ctx(), client, port.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, subnetName, fetchedSubnet.Name)
	assert.Equal(t, portName, fetchedPort.Name)
}

func networkListQueries(t *testing.T, env *Env) {
	client := env.Primary().Network()
	network, subnet := createNetworkWithSubnet(t, env, client)
	first := createPortAt(t, env, client, subnet, "port-a", "192.0.2.10")
	second := createPortAt(t, env, client, subnet, "port-b", "192.0.2.11")

	pages, err := ports.List(client, ports.ListOpts{
		NetworkID: network.ID, Description: first.Description, SortKey: "name", SortDir: "desc",
	}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(pages)
	require.NoError(t, err)

	require.Len(t, listed, 2)
	assert.Equal(t, []string{second.ID, first.ID}, []string{listed[0].ID, listed[1].ID})

	pages, err = ports.List(client, ports.ListOpts{
		NetworkID: network.ID,
		FixedIPs:  []ports.FixedIPOpts{{IPAddress: first.FixedIPs[0].IPAddress}},
	}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err = ports.ExtractPorts(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, first.ID, listed[0].ID)

	pages, err = subnets.List(client, subnets.ListOpts{NetworkID: network.ID, CIDR: "192.0.2.0/24", IPVersion: 4}).
		AllPages(env.Ctx())
	require.NoError(t, err)
	listedSubnets, err := subnets.ExtractSubnets(pages)
	require.NoError(t, err)

	require.Len(t, listedSubnets, 1)
	assert.Equal(t, subnet.ID, listedSubnets[0].ID)

	adminUp := true
	pages, err = networks.List(client, networks.ListOpts{ID: network.ID, AdminStateUp: &adminUp, Status: "ACTIVE"}).
		AllPages(env.Ctx())
	require.NoError(t, err)
	listedNetworks, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)

	require.Len(t, listedNetworks, 1)
	assert.Equal(t, network.ID, listedNetworks[0].ID)

	var paged []string
	err = ports.List(client, ports.ListOpts{
		NetworkID: network.ID, Description: first.Description, Limit: 1, SortKey: "name", SortDir: "asc",
	}).
		EachPage(env.Ctx(), func(_ context.Context, current pagination.Page) (bool, error) {
			items, err := ports.ExtractPorts(current)
			for _, item := range items {
				paged = append(paged, item.ID)
			}
			return true, err
		})
	require.NoError(t, err)

	assert.Equal(t, []string{first.ID, second.ID}, paged)

	query := url.Values{
		"network_id": {network.ID}, "description": {first.Description},
		"sort_key": {"name"}, "sort_dir": {"asc"}, "limit": {"1"}, "page_reverse": {"True"},
	}
	ids, links := listNetworkPage(t, env, client, client.ServiceURL("ports")+"?"+query.Encode(), "ports")
	assert.Equal(t, []string{second.ID}, ids)
	require.Contains(t, links, "previous")
	ids, links = listNetworkPage(t, env, client, links["previous"], "ports")
	assert.Equal(t, []string{first.ID}, ids)
	require.Contains(t, links, "previous")
	ids, links = listNetworkPage(t, env, client, links["previous"], "ports")
	assert.Empty(t, ids)
	require.Contains(t, links, "next")
	ids, _ = listNetworkPage(t, env, client, links["next"], "ports")
	assert.Equal(t, []string{first.ID}, ids)

	for _, tc := range []struct{ collection, filter, want string }{
		{"networks", "id=" + url.QueryEscape(network.ID), network.ID},
		{"subnets", "network_id=" + url.QueryEscape(network.ID), subnet.ID},
	} {
		ids, links = listNetworkPage(t, env, client, client.ServiceURL(tc.collection)+"?"+tc.filter+"&limit=1",
			tc.collection)
		assert.Equal(t, []string{tc.want}, ids)
		require.Contains(t, links, "next")
		ids, _ = listNetworkPage(t, env, client, links["next"], tc.collection)
		assert.Empty(t, ids)
	}
}

func listNetworkPage(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, href, collection string,
) ([]string, map[string]string) {
	t.Helper()
	var body map[string]json.RawMessage
	_, err := client.Get(env.Ctx(), href, &body, nil)
	require.NoError(t, err)
	var items []struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(body[collection], &items))
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	var links []gophercloud.Link
	if raw, ok := body[collection+"_links"]; ok {
		require.NoError(t, json.Unmarshal(raw, &links))
	}
	byRel := make(map[string]string, len(links))
	for _, link := range links {
		byRel[link.Rel] = link.Href
	}
	return ids, byRel
}

func networkSecurityGroups(t *testing.T, env *Env) {
	client := env.Primary().Network()
	var group *groups.SecGroup
	env.Quietly(func() {
		var err error
		group, err = groups.Create(env.Ctx(), client, groups.CreateOpts{
			Name:        env.Name("security-group"),
			Description: "conformance group",
		}).Extract()
		require.NoError(t, err)
		env.Cleanup("security group "+group.ID, func(ctx context.Context) error {
			return groups.Delete(ctx, client, group.ID).ExtractErr()
		})
		require.Len(t, group.Rules, 2)
		for _, rule := range group.Rules {
			require.NoError(t, rules.Delete(env.Ctx(), client, rule.ID).ExtractErr())
		}
	})
	env.Alias(group.ID, "security-group")

	emptied, err := groups.Get(env.Ctx(), client, group.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, env.Name("security-group"), emptied.Name)
	assert.Empty(t, emptied.Rules)

	ruleOptions := rules.CreateOpts{
		Direction:      rules.DirIngress,
		EtherType:      rules.EtherType4,
		SecGroupID:     group.ID,
		Protocol:       rules.ProtocolTCP,
		PortRangeMin:   22,
		PortRangeMax:   22,
		RemoteIPPrefix: "198.51.100.0/24",
		Description:    "ssh",
	}
	rule, err := rules.Create(env.Ctx(), client, ruleOptions).Extract()
	require.NoError(t, err)
	env.Cleanup("security group rule "+rule.ID, func(ctx context.Context) error {
		return rules.Delete(ctx, client, rule.ID).ExtractErr()
	})

	fetchedRule, err := rules.Get(env.Ctx(), client, rule.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, 22, fetchedRule.PortRangeMin)
	assert.Equal(t, "198.51.100.0/24", fetchedRule.RemoteIPPrefix)

	pages, err := rules.List(client, rules.ListOpts{SecGroupID: group.ID, Direction: "ingress"}).AllPages(env.Ctx())
	require.NoError(t, err)
	listedRules, err := rules.ExtractRules(pages)
	require.NoError(t, err)

	require.Len(t, listedRules, 1)
	assert.Equal(t, rule.ID, listedRules[0].ID)

	_, err = rules.Create(env.Ctx(), client, ruleOptions).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	name := env.Name("security-group-renamed")
	description := "renamed group"
	updated, err := groups.Update(env.Ctx(), client, group.ID, groups.UpdateOpts{
		Name:        name,
		Description: &description,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, name, updated.Name)

	fetched, err := groups.Get(env.Ctx(), client, group.ID).Extract()
	require.NoError(t, err)

	assert.Len(t, fetched.Rules, 1)

	groupPages, err := groups.List(client, groups.ListOpts{Name: name}).AllPages(env.Ctx())
	require.NoError(t, err)
	listedGroups, err := groups.ExtractGroups(groupPages)
	require.NoError(t, err)

	require.Len(t, listedGroups, 1)
	assert.Equal(t, group.ID, listedGroups[0].ID)

	require.NoError(t, rules.Delete(env.Ctx(), client, rule.ID).ExtractErr())
	_, err = rules.Get(env.Ctx(), client, rule.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	require.NoError(t, groups.Delete(env.Ctx(), client, group.ID).ExtractErr())
	_, err = groups.Get(env.Ctx(), client, group.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func networkRouters(t *testing.T, env *Env) {
	client := env.Primary().Network()
	network, subnet := createNetworkWithSubnet(t, env, client)
	router := createRouter(t, env, client, nil)

	assert.Equal(t, env.Name("router"), router.Name)

	added, err := routers.AddInterface(env.Ctx(), client, router.ID, routers.AddInterfaceOpts{
		SubnetID: subnet.ID,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("router interface "+added.PortID, func(ctx context.Context) error {
		return routers.RemoveInterface(ctx, client, router.ID, routers.RemoveInterfaceOpts{
			SubnetID: subnet.ID,
		}).Err
	})

	assert.Equal(t, subnet.ID, added.SubnetID)

	interfacePort, err := ports.Get(env.Ctx(), client, added.PortID).Extract()
	require.NoError(t, err)

	assert.Equal(t, router.ID, interfacePort.DeviceID)
	assert.Equal(t, "network:router_interface", interfacePort.DeviceOwner)

	pages, err := ports.List(client, ports.ListOpts{DeviceID: router.ID, NetworkID: network.ID}).AllPages(env.Ctx())
	require.NoError(t, err)
	listedPorts, err := ports.ExtractPorts(pages)
	require.NoError(t, err)

	require.Len(t, listedPorts, 1)
	assert.Equal(t, added.PortID, listedPorts[0].ID)

	err = subnets.Delete(env.Ctx(), client, subnet.ID).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	description := "renamed router"
	updated, err := routers.Update(env.Ctx(), client, router.ID, routers.UpdateOpts{
		Name:        env.Name("router-renamed"),
		Description: &description,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, env.Name("router-renamed"), updated.Name)

	removed, err := routers.RemoveInterface(env.Ctx(), client, router.ID, routers.RemoveInterfaceOpts{
		SubnetID: subnet.ID,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, added.PortID, removed.PortID)

	_, err = ports.Get(env.Ctx(), client, added.PortID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	fetched, err := routers.Get(env.Ctx(), client, router.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, description, fetched.Description)

	require.NoError(t, routers.Delete(env.Ctx(), client, router.ID).ExtractErr())
	_, err = routers.Get(env.Ctx(), client, router.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func networkFloatingIPs(t *testing.T, env *Env) {
	client := env.Primary().Network()
	var externalID string
	var externalSubnets []subnets.Subnet
	env.Quietly(func() {
		externalID = externalNetwork(t, env, client)
		pages, err := subnets.List(client, subnets.ListOpts{NetworkID: externalID}).AllPages(env.Ctx())
		require.NoError(t, err)
		externalSubnets, err = subnets.ExtractSubnets(pages)
		require.NoError(t, err)
	})
	env.Alias(externalID, "external-network")
	for _, subnet := range externalSubnets {
		env.Alias(subnet.ID, fmt.Sprintf("external-subnet-v%d", subnet.IPVersion))
	}
	network, subnet := createNetworkWithSubnet(t, env, client)
	router := createRouter(t, env, client, &routers.GatewayInfo{NetworkID: externalID})

	assert.Equal(t, externalID, router.GatewayInfo.NetworkID)

	_, err := routers.AddInterface(env.Ctx(), client, router.ID, routers.AddInterfaceOpts{
		SubnetID: subnet.ID,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("router interface on "+subnet.ID, func(ctx context.Context) error {
		return routers.RemoveInterface(ctx, client, router.ID, routers.RemoveInterfaceOpts{
			SubnetID: subnet.ID,
		}).Err
	})
	port := createPort(t, env, client, network.ID, "port")

	floatingIP, err := floatingips.Create(env.Ctx(), client, floatingips.CreateOpts{
		FloatingNetworkID: externalID,
		PortID:            port.ID,
		Description:       "conformance floating IP",
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("floating IP "+floatingIP.ID, func(ctx context.Context) error {
		return floatingips.Delete(ctx, client, floatingIP.ID).ExtractErr()
	})

	assert.Equal(t, port.ID, floatingIP.PortID)
	assert.Equal(t, router.ID, floatingIP.RouterID)
	assert.Equal(t, port.FixedIPs[0].IPAddress, floatingIP.FixedIP)

	pages, err := floatingips.List(client, floatingips.ListOpts{PortID: port.ID}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := floatingips.ExtractFloatingIPs(pages)
	require.NoError(t, err)

	require.Len(t, listed, 1)
	assert.Equal(t, floatingIP.ID, listed[0].ID)

	unbound := ""
	disassociated, err := floatingips.Update(env.Ctx(), client, floatingIP.ID, floatingips.UpdateOpts{
		PortID: &unbound,
	}).Extract()
	require.NoError(t, err)

	assert.Empty(t, disassociated.PortID)
	assert.Empty(t, disassociated.RouterID)

	second := createPort(t, env, client, network.ID, "port-b")
	associated, err := floatingips.Update(env.Ctx(), client, floatingIP.ID, floatingips.UpdateOpts{
		PortID: &second.ID,
	}).Extract()
	require.NoError(t, err)

	assert.Equal(t, second.ID, associated.PortID)

	require.NoError(t, ports.Delete(env.Ctx(), client, second.ID).ExtractErr())
	fetched, err := floatingips.Get(env.Ctx(), client, floatingIP.ID).Extract()
	require.NoError(t, err)

	assert.Empty(t, fetched.PortID)

	require.NoError(t, floatingips.Delete(env.Ctx(), client, floatingIP.ID).ExtractErr())
	_, err = floatingips.Get(env.Ctx(), client, floatingIP.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

func networkProjectIsolation(t *testing.T, env *Env) {
	client := env.Primary().Network()
	network, subnet := createNetworkWithSubnet(t, env, client)
	port := createPort(t, env, client, network.ID, "port")
	router := createRouter(t, env, client, nil)
	alt := env.Alt().Network()

	_, err := subnets.Get(env.Ctx(), alt, subnet.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = ports.Get(env.Ctx(), alt, port.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = routers.Get(env.Ctx(), alt, router.ID).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	name := env.Name("renamed")
	_, err = networks.Update(env.Ctx(), alt, network.ID, networks.UpdateOpts{Name: &name}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	err = networks.Delete(env.Ctx(), alt, network.ID).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = ports.Create(env.Ctx(), alt, ports.CreateOpts{NetworkID: network.ID}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	pages, err := networks.List(alt, networks.ListOpts{Name: network.Name}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)

	assert.Empty(t, listed)

	portPages, err := ports.List(alt, ports.ListOpts{NetworkID: network.ID}).AllPages(env.Ctx())
	require.NoError(t, err)
	listedPorts, err := ports.ExtractPorts(portPages)
	require.NoError(t, err)

	assert.Empty(t, listedPorts)
}

func networkErrors(t *testing.T, env *Env) {
	client := env.Primary().Network()
	network, subnet := createNetworkWithSubnet(t, env, client)
	port := createPortAt(t, env, client, subnet, "port", "192.0.2.20")
	missing := "8f2c6d7e-0a1b-4c3d-9e8f-7a6b5c4d3e2f"
	env.Alias(missing, "missing")

	_, err := networks.Get(env.Ctx(), client, missing).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = ports.Create(env.Ctx(), client, ports.CreateOpts{NetworkID: missing}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)

	_, err = subnets.Create(env.Ctx(), client, subnets.CreateOpts{
		NetworkID: network.ID,
		CIDR:      "192.0.2.0/33",
		IPVersion: gophercloud.IPv4,
	}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	_, err = subnets.Create(env.Ctx(), client, subnets.CreateOpts{
		NetworkID: network.ID,
		CIDR:      "192.0.2.128/25",
		IPVersion: gophercloud.IPv4,
	}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)

	_, err = ports.Create(env.Ctx(), client, ports.CreateOpts{
		NetworkID: network.ID,
		FixedIPs:  []ports.IP{{SubnetID: subnet.ID, IPAddress: port.FixedIPs[0].IPAddress}},
	}).Extract()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	err = networks.Delete(env.Ctx(), client, network.ID).ExtractErr()

	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)

	err = ports.Delete(env.Ctx(), client, missing).ExtractErr()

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

func createPort(t *testing.T, env *Env, client *gophercloud.ServiceClient, networkID, suffix string) *ports.Port {
	t.Helper()
	return createPortWith(t, env, client, ports.CreateOpts{NetworkID: networkID}, suffix)
}

func createPortAt(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, subnet *subnets.Subnet, suffix, address string,
) *ports.Port {
	t.Helper()
	return createPortWith(t, env, client, ports.CreateOpts{
		NetworkID: subnet.NetworkID,
		FixedIPs:  []ports.IP{{SubnetID: subnet.ID, IPAddress: address}},
	}, suffix)
}

func createPortWith(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, opts ports.CreateOpts, suffix string,
) *ports.Port {
	t.Helper()
	opts.Name = env.Name(suffix)
	opts.Description = env.Name("ports")
	port, err := ports.Create(env.Ctx(), client, opts).Extract()
	require.NoError(t, err)
	env.Cleanup("port "+port.ID, func(ctx context.Context) error {
		return ports.Delete(ctx, client, port.ID).ExtractErr()
	})
	return port
}

func createRouter(
	t *testing.T, env *Env, client *gophercloud.ServiceClient, gateway *routers.GatewayInfo,
) *routers.Router {
	t.Helper()
	router, err := routers.Create(env.Ctx(), client, routers.CreateOpts{
		Name:        env.Name("router"),
		GatewayInfo: gateway,
	}).Extract()
	require.NoError(t, err)
	env.Cleanup("router "+router.ID, func(ctx context.Context) error {
		return routers.Delete(ctx, client, router.ID).ExtractErr()
	})
	return router
}

func externalNetwork(t *testing.T, env *Env, client *gophercloud.ServiceClient) string {
	t.Helper()
	isExternal := true
	pages, err := networks.List(client, external.ListOptsExt{
		ListOptsBuilder: networks.ListOpts{Name: "public"},
		External:        &isExternal,
	}).AllPages(env.Ctx())
	require.NoError(t, err)
	listed, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	return listed[0].ID
}
