package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/external"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/objects/subnet.py#L170-L196
// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L255-L292
// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/validators/__init__.py#L1492-L1520
func TestGophercloudSubnetServiceTypes(t *testing.T) {
	instance := startServer(t, "")
	admin := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	network, err := networks.Create(ctx, admin, networks.CreateOpts{Name: "services"}).Extract()
	require.NoError(t, err)
	reserved, err := subnets.Create(ctx, admin, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.20.0.0/24", IPVersion: gophercloud.IPv4,
		ServiceTypes: []string{"network:router_interface"},
	}).Extract()
	require.NoError(t, err)

	_, unmatched := ports.Create(ctx, admin, ports.CreateOpts{NetworkID: network.ID}).Extract()
	_, named := ports.Create(ctx, admin, ports.CreateOpts{
		NetworkID: network.ID, FixedIPs: []ports.IP{{SubnetID: reserved.ID}},
	}).Extract()
	general, err := subnets.Create(ctx, admin, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.21.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	ordinary, err := ports.Create(ctx, admin, ports.CreateOpts{NetworkID: network.ID}).Extract()
	require.NoError(t, err)
	router, err := routers.Create(ctx, admin, routers.CreateOpts{Name: "r"}).Extract()
	require.NoError(t, err)
	_, attached := routers.AddInterface(ctx, admin, router.ID,
		routers.AddInterfaceOpts{SubnetID: general.ID}).Extract()
	empty := []string{}
	cleared, err := subnets.Update(ctx, admin, reserved.ID, subnets.UpdateOpts{ServiceTypes: &empty}).Extract()
	require.NoError(t, err)

	assert.Equal(t, []string{"network:router_interface"}, reserved.ServiceTypes)
	assert.True(t, gophercloud.ResponseCodeIs(unmatched, http.StatusConflict), "%v", unmatched)
	assert.ErrorContains(t, unmatched, "IpAddressGenerationFailureNoMatchingSubnet")
	assert.ErrorContains(t, named, "IpAddressGenerationFailureNoMatchingSubnet")
	require.Len(t, ordinary.FixedIPs, 1)
	assert.Equal(t, general.ID, ordinary.FixedIPs[0].SubnetID)
	assert.NoError(t, attached)
	assert.Empty(t, cleared.ServiceTypes)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L312-L350
func TestSubnetServiceTypesSelectAndRefuseSubnets(t *testing.T) {
	instance := startServer(t, "")
	admin := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	network, err := networks.Create(ctx, admin, networks.CreateOpts{Name: "preferred"}).Extract()
	require.NoError(t, err)
	general, err := subnets.Create(ctx, admin, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.30.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	compute, err := subnets.Create(ctx, admin, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.31.0.0/24", IPVersion: gophercloud.IPv4,
		ServiceTypes: []string{"network:floatingip"},
	}).Extract()
	require.NoError(t, err)

	ordinary, err := ports.Create(ctx, admin, ports.CreateOpts{NetworkID: network.ID}).Extract()
	require.NoError(t, err)
	_, ineligible := ports.Create(ctx, admin, ports.CreateOpts{
		NetworkID: network.ID, FixedIPs: []ports.IP{{SubnetID: compute.ID}},
	}).Extract()
	token := map[string]string{"X-Auth-Token": admin.Token()}
	update := "/network/v2.0/subnets/" + general.ID
	invalid := map[string]string{}
	for name, body := range map[string]string{
		"list":   `{"subnet":{"service_types":"network:dhcp"}}`,
		"text":   `{"subnet":{"service_types":[1]}}`,
		"prefix": `{"subnet":{"service_types":["volume:x"]}}`,
		"joined": `{"subnet":{"service_types":["network:dhcp, network:floatingip"]}}`,
	} {
		status, _, response := request(t, instance, http.MethodPut, update, body, token)
		assert.Equal(t, http.StatusBadRequest, status, name)
		invalid[name] = string(response)
	}

	assert.Equal(t, general.ID, ordinary.FixedIPs[0].SubnetID)
	assert.True(t, gophercloud.ResponseCodeIs(ineligible, http.StatusBadRequest), "%v", ineligible)
	assert.ErrorContains(t, ineligible, "because fixed_ips included invalid subnet "+compute.ID)
	assert.Contains(t, invalid["list"], `"Subnet service types must be a list."`)
	assert.Contains(t, invalid["text"], `"InvalidInputSubnetServiceType"`)
	assert.Contains(t, invalid["prefix"], "volume:x does not correspond to a valid device owner.")
	assert.Contains(t, invalid["joined"], "contains more than one service type.")
}

// https://github.com/openstack/neutron-lib/blob/d0a1dda60b45e0b2dcdc49fb4b3a0fa0b75ec400/neutron_lib/api/definitions/subnet_dns_publish_fixed_ip.py
func TestGophercloudSubnetDNSPublishFixedIP(t *testing.T) {
	instance := startServer(t, "")
	admin := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	network, err := networks.Create(ctx, admin, networks.CreateOpts{Name: "published"}).Extract()
	require.NoError(t, err)
	publish, withhold := true, false

	created, err := subnets.Create(ctx, admin, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.40.0.0/24", IPVersion: gophercloud.IPv4, DNSPublishFixedIP: &publish,
	}).Extract()
	require.NoError(t, err)
	updated, err := subnets.Update(ctx, admin, created.ID,
		subnets.UpdateOpts{DNSPublishFixedIP: &withhold}).Extract()
	require.NoError(t, err)

	assert.True(t, created.DNSPublishFixedIP)
	assert.False(t, updated.DNSPublishFixedIP)
	assert.Greater(t, updated.RevisionNumber, created.RevisionNumber)
}

// https://github.com/openstack/neutron/blob/93b49a8faad520d763b6c88767164f98b92ecfb3/neutron/db/ipam_pluggable_backend.py#L255-L292
func TestExternalSubnetServiceTypes(t *testing.T) {
	instance := startServer(t, "")
	admin := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	isExternal := true
	network, err := networks.Create(ctx, admin, external.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "public"}, External: &isExternal,
	}).Extract()
	require.NoError(t, err)
	subnetIDs := map[string]string{}
	for owner, cidr := range map[string]string{
		"network:floatingip": "203.0.113.0/26", "network:router_gateway": "203.0.113.64/26",
	} {
		subnet, err := subnets.Create(ctx, admin, subnets.CreateOpts{
			NetworkID: network.ID, CIDR: cidr, IPVersion: gophercloud.IPv4, ServiceTypes: []string{owner},
		}).Extract()
		require.NoError(t, err)
		subnetIDs[owner] = subnet.ID
	}

	router, routerErr := routers.Create(ctx, admin, routers.CreateOpts{
		Name: "edge", GatewayInfo: &routers.GatewayInfo{NetworkID: network.ID},
	}).Extract()
	floating, floatingErr := floatingips.Create(ctx, admin, floatingips.CreateOpts{
		FloatingNetworkID: network.ID,
	}).Extract()
	_, mismatched := floatingips.Create(ctx, admin, floatingips.CreateOpts{
		FloatingNetworkID: network.ID, SubnetID: subnetIDs["network:router_gateway"],
	}).Extract()

	require.NoError(t, routerErr)
	require.Len(t, router.GatewayInfo.ExternalFixedIPs, 1)
	assert.Equal(t, subnetIDs["network:router_gateway"], router.GatewayInfo.ExternalFixedIPs[0].SubnetID)
	require.NoError(t, floatingErr)
	assert.Regexp(t, `^203\.0\.113\.([1-5]?[0-9]|6[0-3])$`, floating.FloatingIP)
	assert.True(t, gophercloud.ResponseCodeIs(mismatched, http.StatusBadRequest), "%v", mismatched)
}
