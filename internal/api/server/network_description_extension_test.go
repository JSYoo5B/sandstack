package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/groups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/extensions/standardattrdescription.py#L22-L54
// https://github.com/openstack/neutron/blob/0ad890364c4c5d718332c53acf79240f41d1b440/neutron/api/extensions.py#L116-L124
func TestGophercloudDiscoversDescriptionsOnSupportedNetworkResources(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, ctx := newBootClients(t, instance).network, t.Context()
	const alias = "standard-attr-description"

	capability, err := extensions.Get(ctx, client, alias).Extract()

	require.NoError(t, err)
	assert.Equal(t, alias, capability.Name)
	assert.Equal(t, alias, capability.Alias)
	assert.Equal(t, "Extension to add descriptions to standard attributes", capability.Description)
	assert.Equal(t, "2016-02-10T10:00:00-00:00", capability.Updated)
	assert.Empty(t, capability.Links)
	pages, err := extensions.List(client).AllPages(ctx)
	require.NoError(t, err)
	advertised, err := extensions.ExtractExtensions(pages)
	require.NoError(t, err)
	found := 0
	for _, item := range advertised {
		if item.Alias == alias {
			found++
			assert.Equal(t, *capability, item.Extension)
		}
	}
	assert.Equal(t, 1, found)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	status, headers, body := request(t, instance, http.MethodGet, networkExtensionsPath+"/"+alias, "", auth)
	require.Equal(t, http.StatusOK, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, `{"extension":{"name":"standard-attr-description","alias":"standard-attr-description",`+
		`"description":"Extension to add descriptions to standard attributes","updated":"2016-02-10T10:00:00-00:00","links":[]}}`, string(body))

	resources := createFloatingIPResources(t, provider)
	literal := "discovered 설명%2F+\n "
	network, err := networks.Update(ctx, client, resources.networkID, networks.UpdateOpts{Description: &literal}).Extract()
	require.NoError(t, err)
	subnet, err := subnets.Update(ctx, client, resources.subnetID, subnets.UpdateOpts{Description: &literal}).Extract()
	require.NoError(t, err)
	port, err := ports.Update(ctx, client, resources.portID, ports.UpdateOpts{Description: &literal}).Extract()
	require.NoError(t, err)
	router, err := routers.Update(ctx, client, resources.routerID, routers.UpdateOpts{Description: &literal}).Extract()
	require.NoError(t, err)
	group, err := groups.Create(ctx, client, groups.CreateOpts{Name: "discovered descriptions", Description: literal}).Extract()
	require.NoError(t, err)
	rule, err := rules.Create(ctx, client, rules.CreateOpts{
		SecGroupID: group.ID, Direction: rules.DirIngress, EtherType: rules.EtherType4,
		Protocol: rules.ProtocolTCP, PortRangeMin: 443, PortRangeMax: 443, Description: literal,
	}).Extract()
	require.NoError(t, err)
	floatingIP, err := floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: resources.externalNetworkID, PortID: resources.portID, Description: literal,
	}).Extract()
	require.NoError(t, err)
	readNetwork, err := networks.Get(ctx, client, network.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, withoutRevisionState(network), withoutRevisionState(readNetwork))
	readSubnet, err := subnets.Get(ctx, client, subnet.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, subnet, readSubnet)
	readPort, err := ports.Get(ctx, client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, port, readPort)
	readRouter, err := routers.Get(ctx, client, router.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, router, readRouter)
	readGroup, err := groups.Get(ctx, client, group.ID).Extract()
	require.NoError(t, err)
	readRule, err := rules.Get(ctx, client, rule.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, rule, readRule)
	readFloatingIP, err := floatingips.Get(ctx, client, floatingIP.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, "ACTIVE", readFloatingIP.Status)

	pages, err = networks.List(client, networks.ListOpts{Description: literal}).AllPages(ctx)
	require.NoError(t, err)
	listedNetworks, err := networks.ExtractNetworks(pages)
	require.NoError(t, err)
	assert.Equal(t, []networks.Network{*readNetwork}, listedNetworks)
	pages, err = subnets.List(client, subnets.ListOpts{Description: literal}).AllPages(ctx)
	require.NoError(t, err)
	listedSubnets, err := subnets.ExtractSubnets(pages)
	require.NoError(t, err)
	assert.Equal(t, []subnets.Subnet{*readSubnet}, listedSubnets)
	pages, err = ports.List(client, ports.ListOpts{Description: literal}).AllPages(ctx)
	require.NoError(t, err)
	listedPorts, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Equal(t, []ports.Port{*readPort}, listedPorts)
	pages, err = routers.List(client, routers.ListOpts{Description: literal}).AllPages(ctx)
	require.NoError(t, err)
	listedRouters, err := routers.ExtractRouters(pages)
	require.NoError(t, err)
	assert.Equal(t, []routers.Router{*readRouter}, listedRouters)
	pages, err = groups.List(client, groups.ListOpts{Description: literal}).AllPages(ctx)
	require.NoError(t, err)
	listedGroups, err := groups.ExtractGroups(pages)
	require.NoError(t, err)
	assert.Equal(t, []groups.SecGroup{*readGroup}, listedGroups)
	pages, err = rules.List(client, rules.ListOpts{Description: literal}).AllPages(ctx)
	require.NoError(t, err)
	listedRules, err := rules.ExtractRules(pages)
	require.NoError(t, err)
	assert.Equal(t, []rules.SecGroupRule{*readRule}, listedRules)
	pages, err = floatingips.List(client, floatingips.ListOpts{Description: literal}).AllPages(ctx)
	require.NoError(t, err)
	listedFloatingIPs, err := floatingips.ExtractFloatingIPs(pages)
	require.NoError(t, err)
	assert.Equal(t, []floatingips.FloatingIP{*readFloatingIP}, listedFloatingIPs)

	type projection struct{ name, path, wrapper, description string }
	projections := []projection{
		{"network", networksPath + "/" + network.ID, "network", literal},
		{"subnet", subnetsPath + "/" + subnet.ID, "subnet", literal},
		{"port", portsPath + "/" + port.ID, "port", literal},
		{"router", routersPath + "/" + router.ID, "router", literal},
		{"security group", securityGroupsPath + "/" + group.ID, "security_group", literal},
		{"security rule", securityGroupRulesPath + "/" + rule.ID, "security_group_rule", literal},
		{"floating IP", floatingIPsPath + "/" + floatingIP.ID, "floatingip", literal},
	}
	externalNetwork, err := networks.Get(ctx, client, externalNetworkID).Extract()
	require.NoError(t, err)
	externalSubnet, err := subnets.Get(ctx, client, externalSubnetID).Extract()
	require.NoError(t, err)
	assert.Empty(t, externalNetwork.Description)
	assert.Empty(t, externalSubnet.Description)
	projections = append(projections,
		projection{"external network", networksPath + "/" + externalNetworkID, "network", externalNetwork.Description},
		projection{"external subnet", subnetsPath + "/" + externalSubnetID, "subnet", externalSubnet.Description})
	pages, err = ports.List(client, ports.ListOpts{DeviceID: resources.routerID}).AllPages(ctx)
	require.NoError(t, err)
	generatedPorts, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	interfaces := 0
	for _, generated := range generatedPorts {
		if generated.DeviceOwner == "network:router_interface" {
			interfaces++
			assert.Empty(t, generated.Description)
			projections = append(projections, projection{"router interface port", portsPath + "/" + generated.ID, "port", generated.Description})
		}
	}
	assert.Equal(t, 1, interfaces)
	pages, err = groups.List(client, groups.ListOpts{Name: "default"}).AllPages(ctx)
	require.NoError(t, err)
	defaults, err := groups.ExtractGroups(pages)
	require.NoError(t, err)
	require.Len(t, defaults, 1)
	assert.NotEmpty(t, defaults[0].Description)
	projections = append(projections, projection{"default security group", securityGroupsPath + "/" + defaults[0].ID, "security_group", defaults[0].Description})
	require.Len(t, defaults[0].Rules, 4)
	for _, generated := range append(defaults[0].Rules, group.Rules...) {
		read, err := rules.Get(ctx, client, generated.ID).Extract()
		require.NoError(t, err)
		assert.Empty(t, read.Description)
		projections = append(projections, projection{"generated security rule " + read.ID, securityGroupRulesPath + "/" + read.ID, "security_group_rule", read.Description})
	}
	for _, item := range projections {
		t.Run(item.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodGet, item.path, "", auth)
			require.Equal(t, http.StatusOK, status, "%s", body)
			requireJSON(t, headers)
			var response map[string]map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &response))
			require.Contains(t, response, item.wrapper)
			require.Contains(t, response[item.wrapper], "description")
			var description string
			require.NoError(t, json.Unmarshal(response[item.wrapper]["description"], &description))
			assert.Equal(t, item.description, description)
			if item.wrapper == "security_group" {
				var inline []map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(response[item.wrapper]["security_group_rules"], &inline))
				require.NotEmpty(t, inline)
				for _, generated := range inline {
					require.Contains(t, generated, "description")
					var id, description string
					require.NoError(t, json.Unmarshal(generated["id"], &id))
					require.NoError(t, json.Unmarshal(generated["description"], &description))
					want := ""
					if id == rule.ID {
						want = literal
					}
					assert.Equal(t, want, description)
				}
			}
		})
	}
}
