package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/routers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const delegatedSubnetBody = `{"subnet":{"network_id":%q,"ip_version":6,"subnetpool_id":"prefix_delegation",` +
	`"ipv6_ra_mode":"slaac","ipv6_address_mode":"slaac"}}`

func createDelegationNetwork(t *testing.T, client *gophercloud.ServiceClient) string {
	t.Helper()
	network, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "delegated"}).Extract()
	require.NoError(t, err)
	return network.ID
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L963-L1012
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/ipam_pluggable_backend.py#L325-L350
func TestGophercloudUsesDelegatedSubnet(t *testing.T) {
	instance := startServer(t, "")
	client := adminNetworkClient(t, instance.URL, issueAdminToken(t, instance, "").ID)
	ctx := t.Context()
	networkID := createDelegationNetwork(t, client)
	opts := subnets.CreateOpts{
		NetworkID: networkID, IPVersion: gophercloud.IPv6, SubnetPoolID: "prefix_delegation",
		IPv6AddressMode: "slaac", IPv6RAMode: "slaac",
	}

	subnet, err := subnets.Create(ctx, client, opts).Extract()
	require.NoError(t, err)
	second, err := subnets.Create(ctx, client, opts).Extract()
	require.NoError(t, err)
	port, err := ports.Create(ctx, client, ports.CreateOpts{NetworkID: networkID}).Extract()
	require.NoError(t, err)
	router, err := routers.Create(ctx, client, routers.CreateOpts{Name: "delegating"}).Extract()
	require.NoError(t, err)
	attached, err := routers.AddInterface(ctx, client, router.ID, routers.AddInterfaceOpts{SubnetID: subnet.ID}).Extract()
	require.NoError(t, err)
	routerPort, err := ports.Get(ctx, client, attached.PortID).Extract()
	require.NoError(t, err)

	assert.Equal(t, "::/64", subnet.CIDR)
	assert.Equal(t, "::", subnet.GatewayIP)
	assert.Equal(t, "prefix_delegation", subnet.SubnetPoolID)
	assert.Equal(t, []subnets.AllocationPool{{Start: "::1", End: "::ffff:ffff:ffff:ffff"}}, subnet.AllocationPools)
	assert.Equal(t, "::/64", second.CIDR)
	addressed := make([]string, len(port.FixedIPs))
	for i, fixedIP := range port.FixedIPs {
		addressed[i] = fixedIP.SubnetID
	}
	assert.ElementsMatch(t, []string{subnet.ID, second.ID}, addressed)
	require.Len(t, routerPort.FixedIPs, 1)
	assert.Equal(t, subnet.ID, routerPort.FixedIPs[0].SubnetID)
	assert.NotEqual(t, "::", routerPort.FixedIPs[0].IPAddress)
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L826-L846
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/ipam_backend_mixin.py#L87-L98
// https://github.com/openstack/neutron-lib/blob/0798dc5c39d7d4642365e76c0df04f93043c3062/neutron_lib/exceptions/__init__.py#L61-L69
func TestDelegatedSubnetValidationWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	client := adminNetworkClient(t, instance.URL, token)
	for name, test := range map[string]struct{ attributes, message string }{
		"IPv4": {
			`"ip_version":4`,
			"Prefix Delegation can only be used with IPv6 subnets.",
		},
		"stateful router advertisements": {
			`"ip_version":6,"ipv6_ra_mode":"dhcpv6-stateful","ipv6_address_mode":"dhcpv6-stateful"`,
			"IPv6 RA Mode must be SLAAC or Stateless for Prefix Delegation.",
		},
		"stateful addresses": {
			`"ip_version":6,"ipv6_ra_mode":"slaac","ipv6_address_mode":"dhcpv6-stateful"`,
			"IPv6 Address Mode must be SLAAC or Stateless for Prefix Delegation.",
		},
		"allocation pools": {
			`"ip_version":6,"ipv6_ra_mode":"slaac","ipv6_address_mode":"slaac",` +
				`"allocation_pools":[{"start":"::2","end":"::3"}]`,
			"allocation_pools allowed only for specific subnet requests.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			networkID := createDelegationNetwork(t, client)

			status, data := networkPolicySend(t, instance, http.MethodPost, subnetsPath, fmt.Sprintf(
				`{"subnet":{"network_id":%q,"subnetpool_id":"prefix_delegation",%s}}`, networkID, test.attributes), token)

			assert.Equal(t, http.StatusBadRequest, status, "%s", data)
			assert.JSONEq(t, neutronError("BadRequest", "Bad subnets request: "+test.message+"."), string(data))
		})
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/ipam_backend_mixin.py#L243-L283
func TestDelegatedSubnetSharesNoNetworkWithOtherPoolsWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	client := adminNetworkClient(t, instance.URL, token)
	plain := `{"subnet":{"network_id":%q,"ip_version":6,"cidr":"2001:db8:9::/64"}}`

	for name, bodies := range map[string][2]string{
		"plain after delegated": {delegatedSubnetBody, plain},
		"delegated after plain": {plain, delegatedSubnetBody},
	} {
		t.Run(name, func(t *testing.T) {
			networkID := createDelegationNetwork(t, client)
			createPolicyNetworkResource(t, instance, subnetsPath, fmt.Sprintf(bodies[0], networkID), token)

			status, data := networkPolicySend(t, instance, http.MethodPost, subnetsPath,
				fmt.Sprintf(bodies[1], networkID), token)

			assert.Equal(t, http.StatusBadRequest, status, "%s", data)
			assert.JSONEq(t, neutronError("NetworkSubnetPoolAffinityError",
				"Subnets hosted on the same network must be allocated from the same subnet pool."), string(data))
		})
	}
}

// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/db_base_plugin_v2.py#L963-L1012
func TestDelegatedSubnetWithPrefixIsPlainWire(t *testing.T) {
	instance := startServer(t, "")
	token := issueAdminToken(t, instance, "").ID
	networkID := createDelegationNetwork(t, adminNetworkClient(t, instance.URL, token))

	status, data := networkPolicySend(t, instance, http.MethodPost, subnetsPath, fmt.Sprintf(
		`{"subnet":{"network_id":%q,"ip_version":6,"cidr":"2001:db8:7::/64","subnetpool_id":"prefix_delegation"}}`,
		networkID), token)

	require.Equal(t, http.StatusCreated, status, "%s", data)
	var created struct {
		Subnet map[string]any `json:"subnet"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	assert.Equal(t, "2001:db8:7::/64", created.Subnet["cidr"])
	assert.Contains(t, created.Subnet, "subnetpool_id")
	assert.Nil(t, created.Subnet["subnetpool_id"])
}
