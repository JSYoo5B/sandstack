package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func prefixTestNetwork(t *testing.T, client *gophercloud.ServiceClient) *networks.Network {
	t.Helper()
	parent, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "narrow prefix"}).Extract()
	require.NoError(t, err)
	return parent
}

// https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/db/ipam_pluggable_backend.py#L114-L148
// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L419-L425
func TestPortPoolExhaustionUsesNativeMessage(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	parent := prefixTestNetwork(t, client)
	disabled := false
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: parent.ID, CIDR: "198.18.100.0/30", IPVersion: gophercloud.IPv4, EnableDHCP: &disabled,
	}).Extract()
	require.NoError(t, err)
	first, err := ports.Create(t.Context(), client, ports.CreateOpts{NetworkID: parent.ID}).Extract()
	require.NoError(t, err)
	require.Equal(t, []ports.IP{{SubnetID: subnet.ID, IPAddress: "198.18.100.2"}}, first.FixedIPs)
	status, headers, body := request(t, instance, http.MethodPost, portsPath,
		fmt.Sprintf(`{"port":{"network_id":%q}}`, parent.ID), map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusConflict, status, "%s", body)
	requireJSON(t, headers)
	assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"IpAddressGenerationFailure","message":%q,"detail":""}}`,
		"No more IP addresses available on network "+parent.ID+"."), string(body))
	read, err := ports.Get(t.Context(), client, first.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, first, read)
	require.NoError(t, ports.Delete(t.Context(), client, first.ID).ExtractErr())
	retry, err := ports.Create(t.Context(), client, ports.CreateOpts{NetworkID: parent.ID}).Extract()
	require.NoError(t, err)
	assert.Equal(t, first.FixedIPs, retry.FixedIPs)
}

// https://github.com/openstack/neutron-lib/blob/5da6489a724035ee44107a2ef114e157c08bff62/neutron_lib/exceptions/__init__.py#L309-L332
func TestPortInvalidIPUsesNativeMessages(t *testing.T) {
	instance := startServer(t, "")
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	parent := prefixTestNetwork(t, client)
	disabled := false
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: parent.ID, CIDR: "198.18.101.0/30", IPVersion: gophercloud.IPv4, EnableDHCP: &disabled,
	}).Extract()
	require.NoError(t, err)
	for _, test := range []struct{ name, subnetID, kind, explanation string }{
		{"explicit subnet", subnet.ID, "InvalidIpForSubnet", "the specified subnet"},
		{"network selection", "", "InvalidIpForNetwork", "any of the subnets on the specified network"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := ports.Create(t.Context(), client, ports.CreateOpts{
				NetworkID: parent.ID, FixedIPs: []ports.IP{{SubnetID: test.subnetID, IPAddress: "198.18.101.0"}},
			}).Extract()
			require.Error(t, err)
			var response gophercloud.ErrUnexpectedResponseCode
			require.ErrorAs(t, err, &response)
			require.Equal(t, http.StatusBadRequest, response.Actual)
			requireJSON(t, response.ResponseHeader)
			assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":%q,"message":%q,"detail":""}}`, test.kind,
				"IP address 198.18.101.0 is not a valid IP for "+test.explanation+"."), string(response.Body))
		})
	}
	pages, err := ports.List(client, ports.ListOpts{NetworkID: parent.ID}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := ports.ExtractPorts(pages)
	require.NoError(t, err)
	assert.Empty(t, listed)
}

// https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/ipam/utils.py#L20-L80
func TestGophercloudAllocatesIPv4NarrowPrefixHostsWithNullGateway(t *testing.T) {
	for _, test := range []struct {
		name, cidr string
		addresses  []string
	}{
		{"slash31", "198.18.102.0/31", []string{"198.18.102.0", "198.18.102.1"}},
		{"slash32", "198.18.103.9/32", []string{"198.18.103.9"}},
		{"maximum slash32", "255.255.255.255/32", []string{"255.255.255.255"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			instance := startServer(t, "")
			provider := authenticate(t, instance)
			client, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
			require.NoError(t, err)
			parent := prefixTestNetwork(t, client)
			disabled, noGateway := false, ""
			subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
				NetworkID: parent.ID, CIDR: test.cidr, IPVersion: gophercloud.IPv4,
				EnableDHCP: &disabled, GatewayIP: &noGateway,
			}).Extract()
			require.NoError(t, err)
			assert.False(t, subnet.EnableDHCP)
			assert.Empty(t, subnet.GatewayIP)
			assert.Equal(t, []subnets.AllocationPool{{Start: test.addresses[0], End: test.addresses[len(test.addresses)-1]}},
				subnet.AllocationPools)
			status, _, body := request(t, instance, http.MethodGet, subnetsPath+"/"+subnet.ID, "",
				map[string]string{"X-Auth-Token": provider.Token()})
			require.Equal(t, http.StatusOK, status, "%s", body)
			var projection struct {
				Subnet map[string]json.RawMessage `json:"subnet"`
			}
			require.NoError(t, json.Unmarshal(body, &projection))
			assert.Contains(t, projection.Subnet, "gateway_ip")
			assert.JSONEq(t, "null", string(projection.Subnet["gateway_ip"]))
			_, err = ports.Create(t.Context(), client, ports.CreateOpts{
				NetworkID: parent.ID, FixedIPs: []ports.IP{{SubnetID: subnet.ID, IPAddress: test.addresses[0]}},
			}).Extract()
			require.Error(t, err)
			var invalid gophercloud.ErrUnexpectedResponseCode
			require.ErrorAs(t, err, &invalid)
			require.Equal(t, http.StatusBadRequest, invalid.Actual)
			assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"InvalidIpForSubnet","message":%q,"detail":""}}`,
				"IP address "+test.addresses[0]+" is not a valid IP for the specified subnet."), string(invalid.Body))
			if len(test.addresses) == 2 {
				upper, err := ports.Create(t.Context(), client, ports.CreateOpts{
					NetworkID: parent.ID, FixedIPs: []ports.IP{{SubnetID: subnet.ID, IPAddress: test.addresses[1]}},
				}).Extract()
				require.NoError(t, err)
				assert.Equal(t, []ports.IP{{SubnetID: subnet.ID, IPAddress: test.addresses[1]}}, upper.FixedIPs)
				require.NoError(t, ports.Delete(t.Context(), client, upper.ID).ExtractErr())
			}
			allocated := make([]ports.Port, 0, len(test.addresses))
			actualAddresses := make([]string, 0, len(test.addresses))
			for range test.addresses {
				port, err := ports.Create(t.Context(), client, ports.CreateOpts{NetworkID: parent.ID}).Extract()
				require.NoError(t, err)
				require.Len(t, port.FixedIPs, 1)
				assert.Equal(t, subnet.ID, port.FixedIPs[0].SubnetID)
				allocated = append(allocated, *port)
				actualAddresses = append(actualAddresses, port.FixedIPs[0].IPAddress)
			}
			// Native automatic allocation need not choose the lowest free address first.
			assert.ElementsMatch(t, test.addresses, actualAddresses)
			status, headers, body := request(t, instance, http.MethodPost, portsPath,
				fmt.Sprintf(`{"port":{"network_id":%q}}`, parent.ID), map[string]string{"X-Auth-Token": provider.Token()})
			require.Equal(t, http.StatusConflict, status, "%s", body)
			requireJSON(t, headers)
			assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"IpAddressGenerationFailure","message":%q,"detail":""}}`,
				"No more IP addresses available on network "+parent.ID+"."), string(body))
			subnetRead, err := subnets.Get(t.Context(), client, subnet.ID).Extract()
			require.NoError(t, err)
			assert.Equal(t, subnet, subnetRead)
			pages, err := ports.List(client, ports.ListOpts{NetworkID: parent.ID}).AllPages(t.Context())
			require.NoError(t, err)
			listed, err := ports.ExtractPorts(pages)
			require.NoError(t, err)
			assert.ElementsMatch(t, allocated, listed)
			released := allocated[0]
			require.NoError(t, ports.Delete(t.Context(), client, released.ID).ExtractErr())
			retry, err := ports.Create(t.Context(), client, ports.CreateOpts{NetworkID: parent.ID}).Extract()
			require.NoError(t, err)
			assert.Equal(t, released.FixedIPs, retry.FixedIPs)
			for _, retained := range allocated[1:] {
				read, err := ports.Get(t.Context(), client, retained.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, &retained, read)
			}
		})
	}
}

// https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/ipam/requests.py#L132-L149
// https://github.com/openstack/neutron/blob/4d42ed43b40574400da4b931716a50e9752c5fe9/neutron/db/ipam_backend_mixin.py#L56-L62
func TestIPv4NarrowPrefixGatewayAndDHCPMetadata(t *testing.T) {
	gateway := func(value string) *string { return &value }
	const gatewayError = "Invalid input for operation: Gateway is not valid on subnet."
	const dhcpError = "Invalid input for operation: Subnet has a prefix length that is incompatible with DHCP service enabled."
	for _, test := range []struct {
		name, cidr                     string
		gateway                        *string
		dhcp                           bool
		status                         int
		kind, message, returnedGateway string
	}{
		{name: "slash31 omitted gateway", cidr: "198.18.104.0/31", status: http.StatusConflict,
			kind: "IpamValueInvalid", message: "Gateway IP 198.18.104.1 cannot be the network or broadcast IP address 198.18.104.0/31"},
		{name: "slash31 lower gateway", cidr: "198.18.104.0/31", gateway: gateway("198.18.104.0"),
			status: http.StatusBadRequest, kind: "InvalidInput", message: gatewayError},
		{name: "slash31 upper gateway", cidr: "198.18.104.0/31", gateway: gateway("198.18.104.1"),
			status: http.StatusBadRequest, kind: "InvalidInput", message: gatewayError},
		{name: "slash31 outside gateway", cidr: "198.18.104.0/31", gateway: gateway("198.18.104.9"),
			status: http.StatusCreated, returnedGateway: "198.18.104.9"},
		{name: "slash32 omitted gateway", cidr: "198.18.105.9/32",
			status: http.StatusCreated, returnedGateway: "198.18.105.10"},
		{name: "maximum slash32 omitted gateway", cidr: "255.255.255.255/32",
			status: http.StatusInternalServerError, kind: "HTTPInternalServerError",
			message: "Request Failed: internal server error while processing your request."},
		{name: "slash32 sole gateway", cidr: "198.18.105.9/32", gateway: gateway("198.18.105.9"),
			status: http.StatusBadRequest, kind: "InvalidInput", message: gatewayError},
		{name: "slash32 outside gateway", cidr: "198.18.105.9/32", gateway: gateway("198.18.105.20"),
			status: http.StatusCreated, returnedGateway: "198.18.105.20"},
		{name: "slash31 DHCP", cidr: "198.18.104.0/31", gateway: gateway(""), dhcp: true,
			status: http.StatusBadRequest, kind: "InvalidInput", message: dhcpError},
		{name: "slash32 DHCP", cidr: "198.18.105.9/32", gateway: gateway(""), dhcp: true,
			status: http.StatusBadRequest, kind: "InvalidInput", message: dhcpError},
	} {
		t.Run(test.name, func(t *testing.T) {
			instance := startServer(t, "")
			client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
			require.NoError(t, err)
			parent := prefixTestNetwork(t, client)
			result := subnets.Create(t.Context(), client, subnets.CreateOpts{
				NetworkID: parent.ID, CIDR: test.cidr, IPVersion: gophercloud.IPv4,
				EnableDHCP: &test.dhcp, GatewayIP: test.gateway,
			})
			if test.status != http.StatusCreated {
				require.Error(t, result.Err)
				var response gophercloud.ErrUnexpectedResponseCode
				require.ErrorAs(t, result.Err, &response)
				require.Equal(t, test.status, response.Actual)
				assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":%q,"message":%q,"detail":""}}`,
					test.kind, test.message), string(response.Body))
				parentRead, err := networks.Get(t.Context(), client, parent.ID).Extract()
				require.NoError(t, err)
				assert.Equal(t, parent, parentRead)
				return
			}
			created, err := result.Extract()
			require.NoError(t, err)
			assert.Equal(t, test.returnedGateway, created.GatewayIP)
			assert.False(t, created.EnableDHCP)
			read, err := subnets.Get(t.Context(), client, created.ID).Extract()
			require.NoError(t, err)
			assert.Equal(t, created, read)
			enabled := true
			_, err = subnets.Update(t.Context(), client, created.ID, subnets.UpdateOpts{EnableDHCP: &enabled}).Extract()
			require.Error(t, err)
			var response gophercloud.ErrUnexpectedResponseCode
			require.ErrorAs(t, err, &response)
			require.Equal(t, http.StatusBadRequest, response.Actual)
			assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"InvalidInput","message":%q,"detail":""}}`, dhcpError),
				string(response.Body))
			unchanged, err := subnets.Get(t.Context(), client, created.ID).Extract()
			require.NoError(t, err)
			assert.Equal(t, created, unchanged)
		})
	}
}
