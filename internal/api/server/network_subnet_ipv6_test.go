package server_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/external"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGophercloudAllocatesDualStackAddresses(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	network, err := networks.Create(ctx, client, networks.CreateOpts{Name: "dual-stack"}).Extract()
	require.NoError(t, err)
	four, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "10.60.0.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)

	six, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "2001:db8:60::5/64", IPVersion: gophercloud.IPv6,
		IPv6AddressMode: "dhcpv6-stateful", IPv6RAMode: "dhcpv6-stateful",
		DNSNameservers: []string{"2001:db8::53"},
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, 6, six.IPVersion)
	assert.Equal(t, "2001:db8:60::/64", six.CIDR)
	assert.Equal(t, "2001:db8:60::", six.GatewayIP)
	assert.Equal(t, []subnets.AllocationPool{
		{Start: "2001:db8:60::1", End: "2001:db8:60:0:ffff:ffff:ffff:ffff"},
	}, six.AllocationPools)
	assert.Equal(t, "dhcpv6-stateful", six.IPv6AddressMode)
	assert.Equal(t, "dhcpv6-stateful", six.IPv6RAMode)
	pages, err := subnets.List(client, subnets.ListOpts{
		NetworkID: network.ID, IPVersion: 6, IPv6AddressMode: "dhcpv6-stateful", IPv6RAMode: "dhcpv6-stateful",
	}).AllPages(ctx)
	require.NoError(t, err)
	listed, err := subnets.ExtractSubnets(pages)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, six.ID, listed[0].ID)

	port, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: network.ID}).Extract()

	require.NoError(t, err)
	assert.Equal(t, []ports.IP{
		{SubnetID: four.ID, IPAddress: "10.60.0.2"},
		{SubnetID: six.ID, IPAddress: "2001:db8:60::1"},
	}, port.FixedIPs)

	static, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: network.ID, FixedIPs: []ports.IP{{IPAddress: "2001:db8:60::abcd"}},
	}).Extract()

	require.NoError(t, err)
	assert.Equal(t, []ports.IP{{SubnetID: six.ID, IPAddress: "2001:db8:60::abcd"}}, static.FixedIPs)
}

func TestIPv6SubnetValidationWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	create := func(fields string) (int, []byte) {
		t.Helper()
		body := fmt.Sprintf(`{"subnet":{"network_id":%q,%s}}`, fixtureNetworkID, fields)
		status, headers, response := request(t, instance, http.MethodPost, subnetsPath, body, auth)
		requireJSON(t, headers)
		return status, response
	}
	const invalid = "Invalid input for operation: "

	for fields, message := range map[string]string{
		`"ip_version":6,"cidr":"10.0.0.0/24"`: invalid + "cidr '10.0.0.0/24' does not match the ip_version '6'.",
		`"ip_version":6,"cidr":"::/64"`:       invalid + "IPv6 subnet '::' is not supported.",
		`"ip_version":6,"cidr":"2001:db8::/127"`: invalid +
			"Subnet has a prefix length that is incompatible with DHCP service enabled.",
		`"ip_version":6,"cidr":"2001:db8::/64","gateway_ip":"10.0.0.1"`: invalid +
			"gateway_ip '10.0.0.1' does not match the ip_version '6'.",
		`"ip_version":6,"cidr":"2001:db8::/64","dns_nameservers":["192.0.2.1"]`: invalid +
			"dns_nameserver '192.0.2.1' does not match the ip_version '6'.",
		`"ip_version":4,"cidr":"10.0.0.0/24","ipv6_ra_mode":"slaac"`: invalid +
			"ipv6_ra_mode is not valid when ip_version is 4.",
		`"ip_version":6,"cidr":"2001:db8::/64","enable_dhcp":false,"ipv6_address_mode":"dhcpv6-stateful"`: invalid +
			"ipv6_ra_mode or ipv6_address_mode cannot be set when enable_dhcp is set to False.",
		`"ip_version":6,"cidr":"2001:db8::/64","ipv6_ra_mode":"slaac","ipv6_address_mode":"dhcpv6-stateful"`: invalid +
			"ipv6_ra_mode set to 'slaac' with ipv6_address_mode set to 'dhcpv6-stateful' is not valid. " +
			"If both attributes are set, they must be the same value.",
		`"ip_version":6,"cidr":"2001:db8::/64","ipv6_ra_mode":"static"`: "Invalid input for ipv6_ra_mode. " +
			"Reason: static is not in valid_values.",
	} {
		status, body := create(fields)

		require.Equal(t, http.StatusBadRequest, status, "%s: %s", fields, body)
		assert.Contains(t, string(body), message, fields)
	}

	status, body := create(`"ip_version":6,"cidr":"2001:db8::/64","ipv6_address_mode":"dhcpv6-stateful"`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.Contains(t, string(body), `"ipv6_address_mode":"dhcpv6-stateful","ipv6_ra_mode":null`)
}

func TestGophercloudMaintainsAutomaticIPv6Addresses(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	ctx := t.Context()
	network, err := networks.Create(ctx, client, networks.CreateOpts{Name: "slaac"}).Extract()
	require.NoError(t, err)
	mac := "fa:16:3e:00:00:01"
	port, err := ports.Create(ctx, client, portCreateWithMAC{
		CreateOpts: ports.CreateOpts{NetworkID: network.ID}, MACAddress: mac,
	}).Extract()
	require.NoError(t, err)
	require.Empty(t, port.FixedIPs)

	slaac, err := subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "2001:db8:61::/64", IPVersion: gophercloud.IPv6,
		IPv6AddressMode: "slaac", IPv6RAMode: "slaac",
	}).Extract()

	require.NoError(t, err)
	address := []ports.IP{{SubnetID: slaac.ID, IPAddress: "2001:db8:61:0:f816:3eff:fe00:1"}}
	found, err := ports.Get(ctx, client, port.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, address, found.FixedIPs)
	assert.Greater(t, found.RevisionNumber, port.RevisionNumber)

	cleared, err := ports.Update(ctx, client, port.ID, ports.UpdateOpts{FixedIPs: []ports.IP{}}).Extract()
	require.NoError(t, err)
	assert.Equal(t, address, cleared.FixedIPs)

	created, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: network.ID, FixedIPs: []ports.IP{}}).Extract()
	require.NoError(t, err)
	require.Len(t, created.FixedIPs, 1)
	assert.Equal(t, slaac.ID, created.FixedIPs[0].SubnetID)

	_, err = ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: network.ID, FixedIPs: []ports.IP{{IPAddress: "2001:db8:61::10"}},
	}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusBadRequest), "%v", err)
	assert.ErrorContains(t, err, "IPv6 address 2001:db8:61::10 cannot be directly assigned to a port on subnet "+
		slaac.ID+" as the subnet is configured for automatic addresses")

	require.NoError(t, subnets.Delete(ctx, client, slaac.ID).ExtractErr())
	found, err = ports.Get(ctx, client, port.ID).Extract()
	require.NoError(t, err)
	assert.Empty(t, found.FixedIPs)

	_, err = subnets.Create(ctx, client, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "2001:db8:62::/80", IPVersion: gophercloud.IPv6,
		IPv6AddressMode: "dhcpv6-stateless",
	}).Extract()
	assert.ErrorContains(t, err, "Invalid CIDR 2001:db8:62::/80 for IPv6 address mode.")
}

type portCreateWithMAC struct {
	ports.CreateOpts
	MACAddress string
}

func (opts portCreateWithMAC) ToPortCreateMap() (map[string]any, error) {
	body, err := opts.CreateOpts.ToPortCreateMap()
	if err != nil {
		return nil, err
	}
	body["port"].(map[string]any)["mac_address"] = opts.MACAddress
	return body, nil
}

func TestGophercloudAllocatesFloatingIPsFromIPv4Subnets(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{
		Region: "RegionOne", Availability: gophercloud.AvailabilityPublic,
	})
	require.NoError(t, err)
	admin := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	isExternal := true
	network, err := networks.Create(ctx, admin, external.CreateOptsExt{
		CreateOptsBuilder: networks.CreateOpts{Name: "public6"}, External: &isExternal,
	}).Extract()
	require.NoError(t, err)
	six, err := subnets.Create(ctx, admin, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "2001:db8:63::/64", IPVersion: gophercloud.IPv6,
	}).Extract()
	require.NoError(t, err)

	_, err = floatingips.Create(ctx, client, floatingips.CreateOpts{FloatingNetworkID: network.ID}).Extract()
	assert.ErrorContains(t, err, "does not contain any IPv4 subnet")

	_, err = subnets.Create(ctx, admin, subnets.CreateOpts{
		NetworkID: network.ID, CIDR: "198.51.100.0/24", IPVersion: gophercloud.IPv4,
	}).Extract()
	require.NoError(t, err)
	address, err := floatingips.Create(ctx, client, floatingips.CreateOpts{FloatingNetworkID: network.ID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, "198.51.100.2", address.FloatingIP)

	_, err = floatingips.Create(ctx, client, floatingips.CreateOpts{
		FloatingNetworkID: network.ID, SubnetID: six.ID,
	}).Extract()
	assert.ErrorContains(t, err, "Unable to find any IP address on external network "+network.ID+".")
}

func TestServiceSubnetsNarrowIPv6Allocation(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	network, err := networks.Create(ctx, client, networks.CreateOpts{Name: "typed6"}).Extract()
	require.NoError(t, err)
	port, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: network.ID}).Extract()
	require.NoError(t, err)
	typed := func(cidr, mode string) {
		t.Helper()
		_, err := subnets.Create(ctx, client, subnets.CreateOpts{
			NetworkID: network.ID, CIDR: cidr, IPVersion: gophercloud.IPv6, IPv6AddressMode: mode,
			ServiceTypes: []string{"compute:nova"},
		}).Extract()
		require.NoError(t, err)
	}

	typed("2001:db8:64::/64", "slaac")
	typed("2001:db8:65::/64", "dhcpv6-stateful")

	found, err := ports.Get(ctx, client, port.ID).Extract()
	require.NoError(t, err)
	assert.Empty(t, found.FixedIPs)
	_, err = ports.Create(ctx, client, ports.CreateOpts{NetworkID: network.ID}).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
	server, err := ports.Create(ctx, client, ports.CreateOpts{
		NetworkID: network.ID, DeviceOwner: "compute:nova",
	}).Extract()
	require.NoError(t, err)
	assert.Len(t, server.FixedIPs, 2)
}
